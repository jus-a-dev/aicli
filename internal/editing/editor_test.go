package editing_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jus-a-dev/aicli/internal/editing"
)

func TestWholeFileEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.txt")

	edit := editing.Edit{
		Path:       path,
		Strategy:   editing.StrategyWholeFile,
		NewContent: "hello world\n",
	}

	result, err := editing.Apply(edit, "")
	if err != nil {
		t.Fatalf("Apply() error: %v", err)
	}
	if !result.Applied {
		t.Error("expected Applied=true")
	}

	got, _ := os.ReadFile(path)
	if string(got) != "hello world\n" {
		t.Errorf("unexpected content: %q", got)
	}
}

func TestSearchReplaceEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.go")
	original := "func foo() {\n\treturn nil\n}\n"
	os.WriteFile(path, []byte(original), 0o644)

	edit := editing.Edit{
		Path:     path,
		Strategy: editing.StrategySearchReplace,
		Search:   "return nil",
		Replace:  "return errors.New(\"not implemented\")",
	}

	result, err := editing.Apply(edit, "")
	if err != nil {
		t.Fatalf("Apply() error: %v", err)
	}
	expected := "func foo() {\n\treturn errors.New(\"not implemented\")\n}\n"
	if result.After != expected {
		t.Errorf("unexpected content:\ngot:  %q\nwant: %q", result.After, expected)
	}
}

func TestSearchReplaceNotFound(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.txt")
	os.WriteFile(path, []byte("existing content"), 0o644)

	edit := editing.Edit{
		Path:     path,
		Strategy: editing.StrategySearchReplace,
		Search:   "this text does not exist",
		Replace:  "replacement",
	}

	_, err := editing.Apply(edit, "")
	if err == nil {
		t.Error("expected error when search text not found")
	}
}

func TestPreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.txt")
	os.WriteFile(path, []byte("before"), 0o644)

	result, err := editing.Preview(editing.Edit{
		Path:       path,
		Strategy:   editing.StrategyWholeFile,
		NewContent: "after",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Applied {
		t.Error("expected Applied=false for Preview")
	}

	// File should be unchanged
	got, _ := os.ReadFile(path)
	if string(got) != "before" {
		t.Error("Preview should not modify file")
	}
}

func TestCheckpointCreateRestore(t *testing.T) {
	dir := t.TempDir()
	checkDir := filepath.Join(dir, "checkpoints")
	filePath := filepath.Join(dir, "myfile.txt")
	originalContent := "original content\n"
	os.WriteFile(filePath, []byte(originalContent), 0o644)

	cm := editing.NewCheckpointManager(checkDir)

	cp, err := cm.Create("before edit", []string{filePath})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	if cp.ID == "" {
		t.Error("expected non-empty checkpoint ID")
	}

	// Modify the file
	os.WriteFile(filePath, []byte("modified content\n"), 0o644)

	// Restore
	if err := cm.Restore(cp.ID); err != nil {
		t.Fatalf("Restore() error: %v", err)
	}

	got, _ := os.ReadFile(filePath)
	if string(got) != originalContent {
		t.Errorf("expected %q after restore, got %q", originalContent, got)
	}
}

func TestCheckpointList(t *testing.T) {
	dir := t.TempDir()
	checkDir := filepath.Join(dir, "checkpoints")
	filePath := filepath.Join(dir, "f.txt")
	os.WriteFile(filePath, []byte("x"), 0o644)

	cm := editing.NewCheckpointManager(checkDir)
	cm.Create("cp1", []string{filePath})
	cm.Create("cp2", []string{filePath})

	cps, err := cm.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(cps) != 2 {
		t.Errorf("expected 2 checkpoints, got %d", len(cps))
	}
}

func TestParseSearchReplaceBlocks(t *testing.T) {
	input := `Here's the fix:

<<<<<<< SEARCH
old line 1
old line 2
=======
new line 1
new line 2
>>>>>>> REPLACE

Done.`

	edits := editing.ParseSearchReplaceBlocks(input)
	if len(edits) != 1 {
		t.Fatalf("expected 1 edit, got %d", len(edits))
	}
	if edits[0].Search != "old line 1\nold line 2" {
		t.Errorf("unexpected search: %q", edits[0].Search)
	}
	if edits[0].Replace != "new line 1\nnew line 2" {
		t.Errorf("unexpected replace: %q", edits[0].Replace)
	}
}
