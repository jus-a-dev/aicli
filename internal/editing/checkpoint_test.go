package editing_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jus-a-dev/aicli/internal/editing"
)

func TestCheckpointRestoresModifiedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cm := editing.NewCheckpointManager(filepath.Join(dir, ".aicli", "checkpoints"))

	cp, err := cm.Create("before edit", []string{path})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := os.WriteFile(path, []byte("changed by AI\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cm.Restore(cp.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "original\n" {
		t.Errorf("restored content = %q, want %q", got, "original\n")
	}
}

func TestCheckpointRemovesFileThatDidNotExist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.txt")
	cm := editing.NewCheckpointManager(filepath.Join(dir, "cp"))

	cp, err := cm.Create("before create", []string{path})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := os.WriteFile(path, []byte("new file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cm.Restore(cp.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected %s to be removed, stat err = %v", path, err)
	}
}

func TestCheckpointKeepsEmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cm := editing.NewCheckpointManager(filepath.Join(dir, "cp"))

	cp, err := cm.Create("empty", []string{path})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := os.WriteFile(path, []byte("filled"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cm.Restore(cp.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("empty file should still exist: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("restored content = %q, want empty", got)
	}
}

func TestCheckpointLatestAndDelete(t *testing.T) {
	dir := t.TempDir()
	cm := editing.NewCheckpointManager(filepath.Join(dir, "cp"))
	path := filepath.Join(dir, "a.txt")

	first, err := cm.Create("first", []string{path})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	second, err := cm.Create("second", []string{path})
	if err != nil {
		t.Fatal(err)
	}

	latest, err := cm.Latest()
	if err != nil || latest == nil || latest.ID != second.ID {
		t.Fatalf("Latest = %v, %v; want %s", latest, err, second.ID)
	}
	if err := cm.Delete(second.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	latest, err = cm.Latest()
	if err != nil || latest == nil || latest.ID != first.ID {
		t.Fatalf("after Delete, Latest = %v, %v; want %s", latest, err, first.ID)
	}
	if got := first.Paths(); len(got) != 1 || got[0] != path {
		t.Errorf("Paths() = %v, want [%s]", got, path)
	}
}
