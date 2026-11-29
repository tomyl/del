package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

const (
	trashInfoHeader     = "[Trash Info]"
	trashInfoSuffix     = ".trashinfo"
	trashInfoTimeLayout = "2006-01-02T15:04:05"
)

type trashLogEntry struct {
	id           string
	originalPath string
	file         fs.FileInfo
	trashedAt    time.Time
	infoMtime    time.Time
}

func (m *trashManager) Log(w io.Writer, path string) error {
	var abs string
	if path != "" {
		var err error
		abs, err = filepath.Abs(path)
		if err != nil {
			return err
		}
	}
	entries, err := m.logEntries(abs)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		if path == "" {
			_, err := fmt.Fprintln(w, "No entries in trash.")
			return err
		}
		_, err := fmt.Fprintf(w, "No trash entries found for %q.\n", path)
		return err
	}

	table := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	header := "ID\tTRASH TIME\tMTIME\tSIZE (BYTES)"
	if path == "" {
		header += "\tORIGINAL PATH"
	}
	fmt.Fprintln(table, header)
	for _, entry := range entries {
		fmt.Fprintf(table, "%q\t%s\t%s\t%d", entry.id, entry.trashedAt.Local().Format(time.DateTime),
			entry.file.ModTime().Local().Format(time.DateTime), entry.file.Size())
		if path == "" {
			fmt.Fprintf(table, "\t%q", entry.originalPath)
		}
		fmt.Fprintln(table)
	}
	return table.Flush()
}

// An empty path lists one entry per top-level item in the trash.
func (m *trashManager) logEntries(abs string) ([]trashLogEntry, error) {
	infos, err := os.ReadDir(m.infoDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	base, err := filepath.Abs(filepath.Dir(m.root))
	if err != nil {
		return nil, err
	}

	var entries []trashLogEntry
	for _, metadata := range infos {
		id, ok := strings.CutSuffix(metadata.Name(), trashInfoSuffix)
		if !ok || !metadata.Type().IsRegular() || id == "" || id == "." || id == ".." {
			continue
		}
		data, err := os.ReadFile(filepath.Join(m.infoDir, metadata.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		original, trashedAt := parseTrashInfo(string(data), base)
		if original == "" {
			continue
		}
		rel := "."
		if abs != "" {
			rel, err = filepath.Rel(original, abs)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
		}
		file, err := trashedFileInfo(filepath.Join(m.filesDir, id), rel)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := metadata.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		infoMtime := info.ModTime()
		if trashedAt.IsZero() {
			trashedAt = infoMtime
		}
		entries = append(entries, trashLogEntry{
			id:           id,
			originalPath: original,
			file:         file,
			trashedAt:    trashedAt,
			infoMtime:    infoMtime,
		})
	}

	slices.SortStableFunc(entries, func(a, b trashLogEntry) int {
		if order := b.trashedAt.Compare(a.trashedAt); order != 0 {
			return order
		}
		return b.infoMtime.Compare(a.infoMtime)
	})
	return entries, nil
}

func parseTrashInfo(data, base string) (string, time.Time) {
	header, body, _ := strings.Cut(data, "\n")
	if strings.TrimSuffix(header, "\r") != trashInfoHeader {
		return "", time.Time{}
	}
	fields := make(map[string]string, 2)
	for _, line := range strings.Split(body, "\n") {
		key, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if ok && (key == "Path" || key == "DeletionDate") {
			if _, exists := fields[key]; !exists {
				fields[key] = value
			}
		}
	}
	path, err := url.PathUnescape(fields["Path"])
	if err != nil || path == "" {
		return "", time.Time{}
	}
	if !filepath.IsAbs(path) {
		if strings.Contains("/"+path+"/", "/../") {
			return "", time.Time{}
		}
		path = filepath.Join(base, path)
	}
	date, _ := time.ParseInLocation(trashInfoTimeLayout, fields["DeletionDate"], time.Local)
	return filepath.Clean(path), date
}

func trashedFileInfo(path, rel string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if rel == "." {
		return info, err
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if err != nil {
			return nil, err
		}
		// A symlink in a trashed directory only records the link itself.
		if !info.IsDir() {
			return nil, fs.ErrNotExist
		}
		path = filepath.Join(path, part)
		info, err = os.Lstat(path)
	}
	return info, err
}
