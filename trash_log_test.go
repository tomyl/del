package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTrashLog(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", root)
	trash, err := newTrashManager(true)
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mtime := time.Unix(1700000000, 123456789)
	name := "notes +%.txt"
	original := filepath.Join(root, "project", name)
	old := filepath.Join(trash.filesDir, "a-old")
	write(old, "older")
	write(filepath.Join(trash.infoDir, "a-old.trashinfo"),
		"[Trash Info]\nPath="+encodeTrashPath(original)+"\nDeletionDate=2024-01-01T15:04:05\n")
	write(filepath.Join(trash.filesDir, "z-directory", name), "new")
	write(filepath.Join(trash.infoDir, "z-directory.trashinfo"),
		"[Trash Info]\r\nPath=project\r\nDeletionDate=2024-01-02T15:04:05\r\n")
	write(filepath.Join(trash.infoDir, "orphan.trashinfo"),
		"[Trash Info]\nPath="+encodeTrashPath(original)+"\nDeletionDate=2024-01-03T15:04:05\n")
	if err := os.Chtimes(old, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := trash.Log(&out, ""); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "ORIGINAL PATH") ||
		!strings.HasPrefix(lines[1], `"z-directory"`) || !strings.HasSuffix(lines[1], strconv.Quote(filepath.Dir(original))) ||
		!strings.HasPrefix(lines[2], `"a-old"`) || !strings.HasSuffix(lines[2], strconv.Quote(original)) {
		t.Fatalf("unexpected trash log:\n%s", &out)
	}

	out.Reset()
	if err := trash.Log(&out, original); err != nil {
		t.Fatal(err)
	}
	lines = strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[1], `"z-directory"`) || !strings.HasSuffix(lines[1], "  3") {
		t.Fatalf("unexpected file history:\n%s", &out)
	}
	fields := strings.Fields(lines[2])
	if len(fields) != 6 || strings.Join(fields[1:3], " ") != "2024-01-01 15:04:05" ||
		strings.Join(fields[3:5], " ") != mtime.Local().Format(time.DateTime) || fields[5] != "5" {
		t.Errorf("unexpected file history row: %q", lines[2])
	}
}
