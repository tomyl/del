package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseArgsDefaultInteractiveAlways(t *testing.T) {
	opts, paths, err := parseArgs([]string{"file.txt"})
	if err != nil {
		t.Fatalf("parseArgs returned error: %v", err)
	}
	if opts.interactive != interactiveAlways {
		t.Fatalf("interactive=%v, want %v", opts.interactive, interactiveAlways)
	}
	if len(paths) != 1 || paths[0] != "file.txt" {
		t.Fatalf("unexpected paths: %#v", paths)
	}
}

func TestParseArgsForceDisablesPrompt(t *testing.T) {
	opts, _, err := parseArgs([]string{"-f", "file.txt"})
	if err != nil {
		t.Fatalf("parseArgs returned error: %v", err)
	}
	if opts.interactive != interactiveNone {
		t.Fatalf("interactive=%v, want %v", opts.interactive, interactiveNone)
	}
}

func TestParseArgsUndoFlag(t *testing.T) {
	opts, _, err := parseArgs([]string{"--undo"})
	if err != nil {
		t.Fatalf("parseArgs returned error: %v", err)
	}
	if !opts.undo {
		t.Fatal("expected undo flag to be set")
	}
}

func TestPathStatsRecursive(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("abc"), 0o644); err != nil {
		t.Fatalf("WriteFile a.txt failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("12345"), 0o644); err != nil {
		t.Fatalf("WriteFile b.txt failed: %v", err)
	}

	files, bytes, err := pathStats(dir)
	if err != nil {
		t.Fatalf("pathStats returned error: %v", err)
	}
	if files != 2 {
		t.Fatalf("files=%d, want 2", files)
	}
	if bytes != 8 {
		t.Fatalf("bytes=%d, want 8", bytes)
	}
}

func TestHumanizeBytes(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
	}
	for _, tc := range cases {
		got := humanizeBytes(tc.in)
		if got != tc.want {
			t.Fatalf("humanizeBytes(%d)=%q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUndoLastRoundTrip(t *testing.T) {
	root := t.TempDir()
	m := &trashManager{
		root:     root,
		filesDir: filepath.Join(root, "files"),
		infoDir:  filepath.Join(root, "info"),
		undoFile: filepath.Join(root, ".del-last-undo.json"),
	}
	if err := os.MkdirAll(m.filesDir, 0o700); err != nil {
		t.Fatalf("MkdirAll filesDir failed: %v", err)
	}
	if err := os.MkdirAll(m.infoDir, 0o700); err != nil {
		t.Fatalf("MkdirAll infoDir failed: %v", err)
	}

	src := filepath.Join(root, "example.txt")
	content := []byte("hello")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatalf("WriteFile source failed: %v", err)
	}
	files, bytes, err := pathStats(src)
	if err != nil {
		t.Fatalf("pathStats failed: %v", err)
	}
	entry, err := m.Move(src)
	if err != nil {
		t.Fatalf("Move failed: %v", err)
	}
	entry.Files = files
	entry.Bytes = bytes

	if err := m.SaveUndo([]undoEntry{entry}); err != nil {
		t.Fatalf("SaveUndo failed: %v", err)
	}

	entries, restoredFiles, restoredBytes, err := m.UndoLast()
	if err != nil {
		t.Fatalf("UndoLast failed: %v", err)
	}
	if entries != 1 {
		t.Fatalf("entries=%d, want 1", entries)
	}
	if restoredFiles != 1 {
		t.Fatalf("restoredFiles=%d, want 1", restoredFiles)
	}
	if restoredBytes != int64(len(content)) {
		t.Fatalf("restoredBytes=%d, want %d", restoredBytes, len(content))
	}

	got, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("ReadFile restored file failed: %v", err)
	}
	if string(got) != string(content) {
		t.Fatalf("restored content=%q, want %q", got, content)
	}

	if _, err := os.Lstat(filepath.Join(m.filesDir, entry.TrashName)); !os.IsNotExist(err) {
		t.Fatalf("trash entry still present, err=%v", err)
	}
	if _, err := os.Lstat(m.undoFile); !os.IsNotExist(err) {
		t.Fatalf("undo file still present, err=%v", err)
	}
}
