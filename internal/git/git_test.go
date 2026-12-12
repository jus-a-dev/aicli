package git

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func gitCmd(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestAddAndCommitLeavesOtherStagedFilesAlone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Chdir(t.TempDir())
	gitCmd(t, "init", "-q")
	gitCmd(t, "config", "user.email", "test@example.com")
	gitCmd(t, "config", "user.name", "test")
	os.WriteFile("seed.txt", []byte("seed\n"), 0o644)
	gitCmd(t, "add", "seed.txt")
	gitCmd(t, "commit", "-qm", "seed")

	// The user has staged their own work; the agent touched agent.txt.
	os.WriteFile("mine.txt", []byte("user work\n"), 0o644)
	gitCmd(t, "add", "mine.txt")
	os.WriteFile("agent.txt", []byte("agent work\n"), 0o644)

	if err := AddAndCommit(context.Background(), []string{"agent.txt"}, "agent changes"); err != nil {
		t.Fatal(err)
	}

	files := strings.Fields(gitCmd(t, "show", "--name-only", "--format=", "HEAD"))
	if len(files) != 1 || files[0] != "agent.txt" {
		t.Fatalf("commit should contain only agent.txt, got %v", files)
	}
	if staged := gitCmd(t, "diff", "--cached", "--name-only"); strings.TrimSpace(staged) != "mine.txt" {
		t.Fatalf("mine.txt should stay staged, got %q", staged)
	}
}
