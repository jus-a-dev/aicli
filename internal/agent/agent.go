// Package agent implements the planning and execution loop for autonomous tasks.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jus-a-dev/aicli/internal/chat"
	"github.com/jus-a-dev/aicli/internal/editing"
	"github.com/jus-a-dev/aicli/internal/tools"
	"github.com/jus-a-dev/aicli/pkg/types"
)

// Status represents the current agent state.
type Status int

const (
	StatusIdle Status = iota
	StatusPlanning
	StatusExecuting
	StatusWaitingApproval
	StatusDone
	StatusFailed
)

// Event is emitted by the agent loop to report progress.
type Event struct {
	Type    EventType
	Message string
	Tool    string
	Result  string
	Err     error
}

// EventType classifies agent events.
type EventType int

const (
	EventThinking   EventType = iota
	EventTool                 // tool is about to run
	EventToolDone             // tool finished
	EventMessage              // assistant text
	EventDone                 // task complete
	EventError                // unrecoverable error
	EventApproval             // awaiting user approval
	EventCheckpoint           // a checkpoint was saved before a file edit (Message = path, Result = checkpoint ID)
)

// ApprovalFunc is called when the agent needs user approval before executing a tool.
// Return true to proceed, false to skip the tool call.
type ApprovalFunc func(toolName, description string) bool

// Agent runs autonomous multi-step tasks.
type Agent struct {
	session     *chat.Session
	tools       *tools.Registry
	checkpoints *editing.CheckpointManager
	approval    ApprovalFunc
	maxIter     int
	events      chan Event
}

// New creates a new Agent.
func New(
	session *chat.Session,
	toolReg *tools.Registry,
	cm *editing.CheckpointManager,
	approvalFn ApprovalFunc,
	maxIter int,
) *Agent {
	if maxIter <= 0 {
		maxIter = 50
	}
	return &Agent{
		session:     session,
		tools:       toolReg,
		checkpoints: cm,
		approval:    approvalFn,
		maxIter:     maxIter,
		events:      make(chan Event, 64),
	}
}

// Events returns the channel on which the agent emits progress events.
func (a *Agent) Events() <-chan Event { return a.events }

// Run executes the given task autonomously, emitting events on the Events() channel.
// Run blocks until the task is complete, failed, or the context is cancelled.
func (a *Agent) Run(ctx context.Context, task string) error {
	defer close(a.events)

	a.session.SetTools(a.tools.Tools())
	a.session.AddMessage(types.Message{
		Role:    types.RoleUser,
		Content: task,
	})

	for iter := 0; iter < a.maxIter; iter++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		a.emit(Event{Type: EventThinking, Message: fmt.Sprintf("thinking (step %d/%d)", iter+1, a.maxIter)})

		resp, err := a.session.Complete(ctx)
		if err != nil {
			a.emit(Event{Type: EventError, Err: err})
			return err
		}

		// Emit assistant text if present
		if resp.Message.Content != "" {
			a.emit(Event{Type: EventMessage, Message: resp.Message.Content})
		}

		// If no tool calls, the agent has finished
		if len(resp.Message.ToolCalls) == 0 {
			a.emit(Event{Type: EventDone, Message: "task complete"})
			return nil
		}

		// Execute each tool call
		for _, tc := range resp.Message.ToolCalls {
			if ctx.Err() != nil {
				return ctx.Err()
			}

			// Ask for approval on dangerous tools
			if a.approval != nil && isDangerous(tc.Function.Name) {
				desc := fmt.Sprintf("run %s(%s)", tc.Function.Name, tc.Function.Arguments)
				a.emit(Event{Type: EventApproval, Tool: tc.Function.Name, Message: desc})
				if !a.approval(tc.Function.Name, desc) {
					a.session.AddToolResult(types.ToolResult{
						ToolCallID: tc.ID,
						Name:       tc.Function.Name,
						Content:    "user declined to run this tool",
						IsError:    true,
					})
					continue
				}
			}

			cp, err := a.checkpointBeforeEdit(tc)
			if err != nil {
				a.session.AddToolResult(types.ToolResult{
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    "could not save an undo checkpoint, edit skipped: " + err.Error(),
					IsError:    true,
				})
				continue
			}

			a.emit(Event{Type: EventTool, Tool: tc.Function.Name, Message: formatArgs(tc.Function.Arguments)})

			result := a.tools.Execute(ctx, tc)
			if cp != nil {
				if result.IsError {
					// Nothing was written, so this checkpoint would make
					// /undo a no-op. Drop it.
					_ = a.checkpoints.Delete(cp.ID)
				} else {
					for _, path := range cp.Paths() {
						a.emit(Event{Type: EventCheckpoint, Tool: tc.Function.Name, Message: path, Result: cp.ID})
					}
				}
			}

			a.emit(Event{Type: EventToolDone, Tool: tc.Function.Name, Result: result.Content})
			a.session.AddToolResult(result)
		}
	}

	err := fmt.Errorf("agent: reached maximum iterations (%d)", a.maxIter)
	a.emit(Event{Type: EventError, Err: err})
	return err
}

// checkpointBeforeEdit snapshots the target of a file-writing tool so the edit
// can be undone. It returns nil for other tools or when no manager is set.
func (a *Agent) checkpointBeforeEdit(tc types.ToolCall) (*editing.Checkpoint, error) {
	if a.checkpoints == nil || (tc.Function.Name != "write_file" && tc.Function.Name != "edit_file") {
		return nil, nil
	}
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil || args.Path == "" {
		return nil, nil // the tool itself will report the bad arguments
	}
	return a.checkpoints.Create("before "+tc.Function.Name+" "+args.Path, []string{args.Path})
}

func (a *Agent) emit(e Event) {
	if e.Type == EventApproval {
		// Never drop this one: the UI needs it to show the y/n prompt.
		a.events <- e
		return
	}
	select {
	case a.events <- e:
	default:
		// Drop if buffer full (shouldn't happen in practice)
	}
}

// isDangerous returns true for tools that modify state and require confirmation.
func isDangerous(toolName string) bool {
	dangerous := map[string]bool{
		"write_file":  true,
		"edit_file":   true,
		"run_command": true,
	}
	return dangerous[toolName]
}

func formatArgs(argsJSON string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &m); err != nil {
		return argsJSON
	}
	parts := make([]string, 0, len(m))
	for k, v := range m {
		parts = append(parts, fmt.Sprintf("%s=%v", k, v))
	}
	return strings.Join(parts, ", ")
}
