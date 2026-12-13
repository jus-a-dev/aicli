// Package cli provides the Bubble Tea terminal user interface.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jus-a-dev/aicli/internal/agent"
	"github.com/jus-a-dev/aicli/internal/chat"
	"github.com/jus-a-dev/aicli/internal/config"
	"github.com/jus-a-dev/aicli/internal/editing"
	"github.com/jus-a-dev/aicli/internal/git"
	"github.com/jus-a-dev/aicli/internal/providers"
	"github.com/jus-a-dev/aicli/internal/tools"
	"github.com/jus-a-dev/aicli/pkg/types"
)

// --- styles ---

var (
	styleUser      = lipgloss.NewStyle().Foreground(lipgloss.Color("86")).Bold(true)
	styleAssistant = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	styleSystem    = lipgloss.NewStyle().Foreground(lipgloss.Color("241")).Italic(true)
	styleTool      = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	styleApproval  = lipgloss.NewStyle().Foreground(lipgloss.Color("226")).Bold(true)
	styleError     = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	styleBorder    = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("62"))
	styleStatus = lipgloss.NewStyle().
			Foreground(lipgloss.Color("241")).
			Padding(0, 1)
	styleTitle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("86")).
			Bold(true)
)

const helpText = `Available commands:
  /add <file>      Add file to context
  /drop <file>     Remove file from context
  /model <name>    Switch model for the active provider
  /undo            Restore the most recent checkpoint (repeat to go further back)
  /diff            Show git diff --stat
  /commit [msg]    Commit the files the agent changed this session
  /tokens          Show token usage
  /clear           Clear conversation history
  /agent <task>    Run an autonomous agent task (asks before write_file/run_command)
  /exit, /quit     Exit aicli

While the agent waits for approval: y = allow, n/esc = deny.`

// --- messages ---

// Long-running work (streaming, agent runs) runs in a goroutine and reports
// back through a per-operation channel; waitFor turns the next value on that
// channel into a tea.Msg, and Update re-subscribes until the work is done.

type streamTokenMsg string
type streamDoneMsg struct{ err error }
type agentEventMsg agent.Event
type agentDoneMsg struct{ err error }
type infoMsg string
type errorMsg error

// approvalRequestMsg asks the user to allow or deny a tool call.
// The agent goroutine blocks until a value is sent on reply.
type approvalRequestMsg struct {
	tool  string
	desc  string
	reply chan bool
}

func waitFor(sub <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-sub
		if !ok {
			return nil
		}
		return msg
	}
}

// --- model ---

// Model is the root Bubble Tea model.
type Model struct {
	cfg      *config.Config
	provider providers.Provider
	session  *chat.Session
	toolReg  *tools.Registry
	checkMgr *editing.CheckpointManager

	viewport viewport.Model
	textarea textarea.Model
	spinner  spinner.Model

	history   []string // rendered message lines
	width     int
	height    int
	loading   bool
	context   []string // files added via /add
	statusMsg string

	sub      chan tea.Msg        // events from the running operation
	cancelFn context.CancelFunc  // cancels the running operation
	pending  *approvalRequestMsg // non-nil while waiting for y/n
	touched  map[string]bool     // files the agent wrote this session

	replyLine int  // history index the streamed reply is written to
	cancelled bool // esc was pressed; drop late tokens and approvals
}

// New creates the root model.
func New(cfg *config.Config, p providers.Provider) *Model {
	ti := textarea.New()
	ti.Placeholder = "Ask anything... (/help for commands)"
	ti.Focus()
	ti.SetHeight(3)
	ti.CharLimit = 0

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("86"))

	vp := viewport.New(80, 20)

	return &Model{
		cfg:      cfg,
		provider: p,
		session:  newSession(cfg, p, "session"),
		toolReg:  tools.New(),
		checkMgr: editing.NewCheckpointManager(".aicli/checkpoints"),
		viewport: vp,
		textarea: ti,
		spinner:  sp,
		touched:  make(map[string]bool),
	}
}

func newSession(cfg *config.Config, p providers.Provider, prefix string) *chat.Session {
	_, opts, _ := cfg.ActiveProvider()
	return chat.NewSession(fmt.Sprintf("%s-%d", prefix, os.Getpid()), p, opts.MaxTokens, opts.Temperature)
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(textarea.Blink, m.spinner.Tick)
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.viewport.Width = msg.Width
		m.viewport.Height = msg.Height - 8
		m.textarea.SetWidth(msg.Width - 2)

	case tea.KeyMsg:
		if m.pending != nil {
			return m, m.answerApproval(msg)
		}
		switch msg.Type {
		case tea.KeyCtrlC:
			if m.cancelFn != nil {
				m.cancelFn()
			}
			return m, tea.Quit
		case tea.KeyEsc:
			if m.loading && m.cancelFn != nil {
				m.cancelFn()
				m.cancelled = true
				m.appendHistory(styleSystem.Render("cancelled"))
				return m, nil
			}
		case tea.KeyEnter:
			if !msg.Alt {
				return m, m.handleSubmit()
			}
		}

	case streamTokenMsg:
		if !m.cancelled {
			m.appendToReply(string(msg))
			m.refresh()
		}
		return m, waitFor(m.sub)

	case streamDoneMsg:
		m.finish()
		if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
			m.appendHistory(styleError.Render("Error: " + msg.err.Error()))
		}
		usage := m.session.TokenUsage()
		m.statusMsg = fmt.Sprintf("tokens: %d in / %d out", usage.InputTokens, usage.OutputTokens)
		return m, nil

	case agentEventMsg:
		m.handleAgentEvent(agent.Event(msg))
		return m, waitFor(m.sub)

	case approvalRequestMsg:
		if m.cancelled {
			msg.reply <- false // the run is already cancelled; never prompt
			return m, waitFor(m.sub)
		}
		m.pending = &msg
		m.appendHistory(styleApproval.Render(fmt.Sprintf("  ? allow %s? [y/n]", msg.desc)))
		return m, nil // resubscribe after the user answers

	case agentDoneMsg:
		m.finish()
		return m, nil

	case infoMsg:
		m.appendHistory(styleSystem.Render(string(msg)))
		return m, nil

	case errorMsg:
		m.appendHistory(styleError.Render("Error: " + msg.Error()))
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		cmds = append(cmds, cmd)
	}

	var taCmd, vpCmd tea.Cmd
	m.textarea, taCmd = m.textarea.Update(msg)
	m.viewport, vpCmd = m.viewport.Update(msg)
	cmds = append(cmds, taCmd, vpCmd)

	return m, tea.Batch(cmds...)
}

// View implements tea.Model.
func (m *Model) View() string {
	if m.width == 0 {
		return "Loading..."
	}

	provName, opts, _ := m.cfg.ActiveProvider()
	title := styleTitle.Render("⚡ aicli") + styleStatus.Render(
		fmt.Sprintf("│ %s / %s │ %s", provName, opts.Model, m.statusMsg),
	)

	conv := styleBorder.
		Width(m.width - 2).
		Height(m.height - 8).
		Render(m.viewport.View())

	var inputLabel string
	switch {
	case m.pending != nil:
		inputLabel = styleApproval.Render("approve? y / n")
	case m.loading:
		inputLabel = m.spinner.View() + " thinking... (esc to cancel)"
	default:
		inputLabel = styleUser.Render("> ")
	}

	input := styleBorder.Width(m.width - 2).Render(
		inputLabel + "\n" + m.textarea.View(),
	)

	var ctxLine string
	if len(m.context) > 0 {
		ctxLine = styleSystem.Render(fmt.Sprintf("context: %s", strings.Join(m.context, ", "))) + "\n"
	}

	return title + "\n" + conv + "\n" + ctxLine + input
}

// --- handlers ---

func (m *Model) handleSubmit() tea.Cmd {
	input := strings.TrimSpace(m.textarea.Value())
	if input == "" {
		return nil
	}
	if m.loading {
		m.appendHistory(styleSystem.Render("busy: wait for the current reply or press esc"))
		return nil
	}
	m.textarea.Reset()

	if strings.HasPrefix(input, "/") {
		return m.handleSlashCommand(input)
	}

	m.appendHistory(styleUser.Render("You: ") + input)
	m.session.AddMessage(types.Message{Role: types.RoleUser, Content: m.buildContextualMessage(input)})
	m.appendHistory(styleAssistant.Render("Assistant: "))
	m.replyLine = len(m.history) - 1
	return m.streamResponse()
}

func (m *Model) handleSlashCommand(input string) tea.Cmd {
	parts := strings.Fields(input)
	cmd := parts[0]
	args := parts[1:]

	switch cmd {
	case "/help":
		m.appendHistory(styleSystem.Render(helpText))

	case "/add":
		if len(args) > 0 {
			m.context = append(m.context, args[0])
			m.appendHistory(styleSystem.Render(fmt.Sprintf("✓ added %s to context", args[0])))
		}

	case "/drop":
		if len(args) > 0 {
			newCtx := m.context[:0]
			for _, f := range m.context {
				if f != args[0] {
					newCtx = append(newCtx, f)
				}
			}
			m.context = newCtx
			m.appendHistory(styleSystem.Render(fmt.Sprintf("✓ removed %s from context", args[0])))
		}

	case "/model":
		return m.switchModel(args)

	case "/clear":
		m.history = nil
		m.session = newSession(m.cfg, m.provider, "session")
		m.appendHistory(styleSystem.Render("conversation cleared"))

	case "/tokens":
		usage := m.session.TokenUsage()
		m.appendHistory(styleSystem.Render(fmt.Sprintf(
			"tokens: %d input / %d output / %d total",
			usage.InputTokens, usage.OutputTokens, usage.TotalTokens,
		)))

	case "/undo":
		return m.undoLastCheckpoint()

	case "/diff":
		return showDiff()

	case "/commit":
		return m.commitChanges(strings.Join(args, " "))

	case "/agent":
		if len(args) == 0 {
			m.appendHistory(styleError.Render("usage: /agent <task>"))
			return nil
		}
		task := strings.Join(args, " ")
		m.appendHistory(styleSystem.Render(fmt.Sprintf("🤖 starting agent: %s", task)))
		return m.runAgent(task)

	case "/exit", "/quit", "/q":
		return tea.Quit

	default:
		m.appendHistory(styleError.Render(fmt.Sprintf("unknown command: %s (type /help)", cmd)))
	}
	return nil
}

// streamResponse streams the assistant reply token by token into the viewport.
func (m *Model) streamResponse() tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	sub := make(chan tea.Msg, 64)
	m.start(sub, cancel)

	session := m.session
	go func() {
		defer cancel()
		ch, err := session.Stream(ctx)
		if err != nil {
			sub <- streamDoneMsg{err: err}
			return
		}
		var streamErr error
		// Range until the channel closes: Session appends the assistant
		// message to history just before closing it.
		for evt := range ch {
			if evt.Err != nil && streamErr == nil {
				streamErr = evt.Err
			}
			if evt.Delta != "" {
				sub <- streamTokenMsg(evt.Delta)
			}
		}
		if streamErr == nil {
			streamErr = ctx.Err()
		}
		sub <- streamDoneMsg{err: streamErr}
	}()
	return waitFor(sub)
}

// runAgent runs an autonomous task, forwarding agent events to the UI and
// pausing for y/n approval before dangerous tools.
func (m *Model) runAgent(task string) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	sub := make(chan tea.Msg, 64)
	m.start(sub, cancel)

	autoApprove := m.cfg.Agent.AutoApprove || !m.cfg.Agent.ConfirmDangerous
	replies := make(chan chan bool, 1)
	approve := func(tool, desc string) bool {
		if autoApprove {
			return true
		}
		// Hand the reply channel to the forwarder below, which turns the
		// EventApproval preceding this call into a prompt. Sending through
		// the forwarder keeps the prompt after every earlier agent event.
		reply := make(chan bool, 1)
		replies <- reply // buffered; the agent asks for one approval at a time
		select {
		case ok := <-reply:
			return ok
		case <-ctx.Done():
			return false
		}
	}

	a := agent.New(newSession(m.cfg, m.provider, "agent"), m.toolReg, m.checkMgr,
		approve, m.cfg.Agent.MaxIterations)

	go func() {
		defer cancel()
		errCh := make(chan error, 1)
		go func() { errCh <- a.Run(ctx, task) }()
		for evt := range a.Events() {
			if evt.Type == agent.EventApproval && !autoApprove {
				select {
				case reply := <-replies:
					sub <- approvalRequestMsg{tool: evt.Tool, desc: evt.Message, reply: reply}
				case <-ctx.Done():
				}
				continue
			}
			sub <- agentEventMsg(evt)
		}
		sub <- agentDoneMsg{err: <-errCh}
	}()
	return waitFor(sub)
}

func (m *Model) answerApproval(key tea.KeyMsg) tea.Cmd {
	var allow bool
	switch {
	case key.String() == "y" || key.String() == "Y":
		allow = true
	case key.String() == "n" || key.String() == "N" || key.Type == tea.KeyEsc:
		allow = false
	case key.Type == tea.KeyCtrlC:
		m.pending.reply <- false
		m.pending = nil
		if m.cancelFn != nil {
			m.cancelFn()
		}
		return tea.Quit
	default:
		return nil // ignore other keys while waiting
	}
	m.pending.reply <- allow
	verdict := "denied"
	if allow {
		verdict = "allowed"
	}
	m.appendHistory(styleSystem.Render(fmt.Sprintf("    %s %s", verdict, m.pending.tool)))
	m.pending = nil
	return waitFor(m.sub)
}

func (m *Model) handleAgentEvent(evt agent.Event) {
	switch evt.Type {
	case agent.EventMessage:
		m.appendHistory(styleAssistant.Render("Agent: ") + evt.Message)
	case agent.EventTool:
		m.appendHistory(styleTool.Render(fmt.Sprintf("  🔧 %s(%s)", evt.Tool, evt.Message)))
	case agent.EventToolDone:
		result := evt.Result
		if len(result) > 200 {
			result = result[:200] + "..."
		}
		m.appendHistory(styleTool.Render(fmt.Sprintf("     ✓ %s", result)))
	case agent.EventCheckpoint:
		m.touched[evt.Message] = true
		m.appendHistory(styleSystem.Render(fmt.Sprintf("     checkpoint saved for %s (/undo to revert)", evt.Message)))
	case agent.EventDone:
		m.appendHistory(styleSystem.Render("✓ agent task complete"))
	case agent.EventError:
		m.appendHistory(styleError.Render("✗ agent error: " + evt.Err.Error()))
	}
}

func (m *Model) switchModel(args []string) tea.Cmd {
	if len(args) == 0 {
		_, opts, _ := m.cfg.ActiveProvider()
		m.appendHistory(styleSystem.Render("current model: " + opts.Model + " (usage: /model <name>)"))
		return nil
	}
	name, opts, err := m.cfg.ActiveProvider()
	if err != nil {
		m.appendHistory(styleError.Render("Error: " + err.Error()))
		return nil
	}
	previous := opts.Model
	m.cfg.SetActiveModel(args[0])
	_, opts, _ = m.cfg.ActiveProvider()
	p, err := providers.Build(name, opts)
	if err != nil {
		m.cfg.SetActiveModel(previous)
		m.appendHistory(styleError.Render("Error: " + err.Error()))
		return nil
	}
	m.provider = p
	m.session.SetProvider(p)
	m.appendHistory(styleSystem.Render(fmt.Sprintf("✓ switched %s model: %s → %s", name, previous, args[0])))
	return nil
}

func (m *Model) undoLastCheckpoint() tea.Cmd {
	checkMgr := m.checkMgr
	return func() tea.Msg {
		cp, err := checkMgr.Latest()
		if err != nil {
			return errorMsg(err)
		}
		if cp == nil {
			return errorMsg(fmt.Errorf("no checkpoint to restore"))
		}
		if err := checkMgr.Restore(cp.ID); err != nil {
			return errorMsg(err)
		}
		if err := checkMgr.Delete(cp.ID); err != nil {
			return errorMsg(err)
		}
		return infoMsg(fmt.Sprintf("✓ restored %s (%s, %s)",
			strings.Join(cp.Paths(), ", "), cp.Label, cp.Timestamp.Format("15:04:05")))
	}
}

// commitChanges stages only the files the agent wrote this session.
func (m *Model) commitChanges(message string) tea.Cmd {
	paths := make([]string, 0, len(m.touched))
	for p := range m.touched {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if message == "" {
		message = "aicli: apply agent changes"
	}
	return func() tea.Msg {
		ctx := context.Background()
		if !git.IsRepo(ctx) {
			return errorMsg(fmt.Errorf("not inside a git repository"))
		}
		var existing []string
		for _, p := range paths {
			if _, err := os.Stat(p); err == nil {
				existing = append(existing, p)
			}
		}
		if len(existing) == 0 {
			return errorMsg(fmt.Errorf("no agent changes to commit"))
		}
		if err := git.AddAndCommit(ctx, existing, message); err != nil {
			return errorMsg(err)
		}
		return infoMsg(fmt.Sprintf("✓ committed %d file(s): %s", len(existing), message))
	}
}

func showDiff() tea.Cmd {
	return func() tea.Msg {
		diff, err := git.Diff(context.Background(), false)
		if err != nil {
			return errorMsg(err)
		}
		if strings.TrimSpace(diff) == "" {
			return infoMsg("(no changes)")
		}
		return infoMsg("git diff:\n" + diff)
	}
}

// --- helpers ---

func (m *Model) start(sub chan tea.Msg, cancel context.CancelFunc) {
	m.sub = sub
	m.cancelFn = cancel
	m.loading = true
	m.cancelled = false
}

func (m *Model) finish() {
	m.loading = false
	m.cancelFn = nil
	m.sub = nil
}

func (m *Model) refresh() {
	m.viewport.SetContent(strings.Join(m.history, "\n"))
	m.viewport.GotoBottom()
}

func (m *Model) appendHistory(line string) {
	m.history = append(m.history, line)
	m.refresh()
}

// appendToReply adds streamed text to the reply's own line, so status lines
// appended mid-stream (e.g. "busy") don't get tokens glued onto them.
func (m *Model) appendToReply(delta string) {
	if m.replyLine < 0 || m.replyLine >= len(m.history) {
		m.history = append(m.history, delta)
		m.replyLine = len(m.history) - 1
		return
	}
	m.history[m.replyLine] += delta
}

func (m *Model) buildContextualMessage(input string) string {
	if len(m.context) == 0 {
		return input
	}
	var sb strings.Builder
	sb.WriteString(input)
	sb.WriteString("\n\nContext files:\n")
	for _, path := range m.context {
		content, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(&sb, "\n[%s: could not read: %v]\n", path, err)
			continue
		}
		fmt.Fprintf(&sb, "\n--- %s ---\n%s\n", path, string(content))
	}
	return sb.String()
}
