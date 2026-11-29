package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const version = "0.1.0"

type interactiveMode int

const (
	interactiveNone interactiveMode = iota
	interactiveOnce
	interactiveAlways
)

type options struct {
	force         bool
	dir           bool
	recursive     bool
	verbose       bool
	preserveRoot  bool
	oneFileSystem bool
	interactive   interactiveMode
	emptyTrash    bool
	undo          bool
	log           bool
	showHelp      bool
	showVersion   bool
}

func main() {
	opts, paths, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	if opts.showHelp {
		printHelp()
		return
	}
	if opts.showVersion {
		fmt.Printf("del %s\n", version)
		return
	}

	var logPath string
	if opts.log {
		if opts.emptyTrash || opts.undo {
			fmt.Fprintln(os.Stderr, "--log cannot be combined with --empty-trash or --undo")
			os.Exit(2)
		}
		if len(paths) > 1 || (len(paths) == 1 && paths[0] == "") {
			fmt.Fprintln(os.Stderr, "--log accepts at most one file")
			os.Exit(2)
		}
		if len(paths) == 1 {
			logPath = paths[0]
		}
	}

	trash, err := newTrashManager(!opts.log)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize trash: %v\n", err)
		os.Exit(1)
	}
	if opts.log {
		if err := trash.Log(os.Stdout, logPath); err != nil {
			fmt.Fprintf(os.Stderr, "failed to list trash: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if opts.emptyTrash {
		if len(paths) > 0 {
			fmt.Fprintln(os.Stderr, "--empty-trash cannot be combined with paths")
			os.Exit(2)
		}
		if opts.undo {
			fmt.Fprintln(os.Stderr, "--empty-trash cannot be combined with --undo")
			os.Exit(2)
		}
		if err := trash.Empty(); err != nil {
			fmt.Fprintf(os.Stderr, "failed to empty trash: %v\n", err)
			os.Exit(1)
		}
		if opts.verbose {
			fmt.Println("emptied trash")
		}
		return
	}

	if opts.undo {
		if len(paths) > 0 {
			fmt.Fprintln(os.Stderr, "--undo cannot be combined with paths")
			os.Exit(2)
		}
		entries, files, bytes, err := trash.UndoLast()
		if err != nil {
			fmt.Fprintf(os.Stderr, "failed to undo: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("restored %d item(s): %d file(s), %s\n", entries, files, humanizeBytes(bytes))
		return
	}

	if len(paths) == 0 {
		if opts.force {
			return
		}
		fmt.Fprintln(os.Stderr, "missing operand")
		fmt.Fprintln(os.Stderr, "Try 'del --help' for more information.")
		os.Exit(1)
	}

	tasks, err := plan(paths, opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if opts.interactive == interactiveOnce && shouldPromptOnce(tasks, opts) {
		ok, err := prompt("remove all arguments by moving them to trash? ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "prompt failed: %v\n", err)
			os.Exit(1)
		}
		if !ok {
			return
		}
	}

	hadErr := false
	movedFiles := int64(0)
	movedBytes := int64(0)
	undoEntries := make([]undoEntry, 0, len(tasks))
	for _, t := range tasks {
		if opts.interactive == interactiveAlways {
			ok, err := prompt(fmt.Sprintf("remove %q by moving to trash? ", t.path))
			if err != nil {
				fmt.Fprintf(os.Stderr, "prompt failed: %v\n", err)
				hadErr = true
				continue
			}
			if !ok {
				continue
			}
		}

		files, bytes, statErr := pathStats(t.path)
		if statErr != nil {
			if opts.force && (errors.Is(statErr, os.ErrNotExist) || errors.Is(statErr, fs.ErrNotExist)) {
				continue
			}
			fmt.Fprintf(os.Stderr, "cannot remove %q: %v\n", t.path, statErr)
			hadErr = true
			continue
		}

		entry, err := trash.Move(t.path)
		if err != nil {
			if opts.force && (errors.Is(err, os.ErrNotExist) || errors.Is(err, fs.ErrNotExist)) {
				continue
			}
			fmt.Fprintf(os.Stderr, "cannot remove %q: %v\n", t.path, err)
			hadErr = true
			continue
		}
		if opts.verbose {
			fmt.Printf("trashed %q\n", t.path)
		}
		entry.Files = files
		entry.Bytes = bytes
		undoEntries = append(undoEntries, entry)
		movedFiles += files
		movedBytes += bytes
	}

	if len(undoEntries) > 0 {
		if err := trash.SaveUndo(undoEntries); err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to save undo metadata: %v\n", err)
		}
	}
	fmt.Printf("moved %d file(s) to trash, %s\n", movedFiles, humanizeBytes(movedBytes))

	if hadErr {
		os.Exit(1)
	}
}

type removalTask struct {
	path string
}

func plan(paths []string, opts options) ([]removalTask, error) {
	seen := map[string]struct{}{}
	out := make([]removalTask, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		if p == "/" && opts.preserveRoot {
			return nil, fmt.Errorf("it is dangerous to operate recursively on '/'")
		}
		info, err := os.Lstat(p)
		if err != nil {
			if opts.force && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if info.IsDir() {
			if !opts.recursive && !opts.dir {
				return nil, fmt.Errorf("cannot remove %q: Is a directory", p)
			}
			if opts.dir {
				empty, err := dirEmpty(p)
				if err != nil {
					return nil, err
				}
				if !empty && !opts.recursive {
					return nil, fmt.Errorf("cannot remove %q: Directory not empty", p)
				}
			}
			if opts.oneFileSystem {
				ok, err := onSingleFilesystem(p)
				if err != nil {
					return nil, err
				}
				if !ok {
					return nil, fmt.Errorf("cannot remove %q: crosses filesystem boundaries", p)
				}
			}
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[abs]; exists {
			continue
		}
		seen[abs] = struct{}{}
		out = append(out, removalTask{path: p})
	}
	return out, nil
}

func shouldPromptOnce(tasks []removalTask, opts options) bool {
	if len(tasks) > 3 {
		return true
	}
	if opts.recursive {
		for _, t := range tasks {
			info, err := os.Lstat(t.path)
			if err == nil && info.IsDir() {
				return true
			}
		}
	}
	return false
}

func dirEmpty(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return true, nil
	}
	return false, err
}

func onSingleFilesystem(root string) (bool, error) {
	rootDev, err := deviceID(root)
	if err != nil {
		return false, err
	}
	ok := true
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dev, err := deviceID(path)
		if err != nil {
			return err
		}
		if dev != rootDev {
			ok = false
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return ok, nil
}

func deviceID(path string) (uint64, error) {
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Dev), nil
}

func prompt(q string) (bool, error) {
	fmt.Fprint(os.Stderr, q)
	r := bufio.NewReader(os.Stdin)
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	line = strings.TrimSpace(strings.ToLower(line))
	return line == "y" || line == "yes", nil
}

func parseArgs(args []string) (options, []string, error) {
	opts := options{preserveRoot: true, interactive: interactiveAlways}
	paths := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			paths = append(paths, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			paths = append(paths, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name := strings.TrimPrefix(a, "--")
			switch name {
			case "force":
				opts.force = true
				opts.interactive = interactiveNone
			case "interactive":
				opts.interactive = interactiveAlways
			case "interactive=never":
				opts.interactive = interactiveNone
			case "interactive=once":
				opts.interactive = interactiveOnce
			case "interactive=always":
				opts.interactive = interactiveAlways
			case "recursive", "directory":
				opts.recursive = true
			case "dir":
				opts.dir = true
			case "verbose":
				opts.verbose = true
			case "help":
				opts.showHelp = true
			case "version":
				opts.showVersion = true
			case "preserve-root":
				opts.preserveRoot = true
			case "no-preserve-root":
				opts.preserveRoot = false
			case "one-file-system":
				opts.oneFileSystem = true
			case "empty-trash":
				opts.emptyTrash = true
			case "undo":
				opts.undo = true
			case "log":
				opts.log = true
			default:
				return options{}, nil, fmt.Errorf("unrecognized option %q", a)
			}
			continue
		}
		for _, c := range strings.TrimPrefix(a, "-") {
			switch c {
			case 'f':
				opts.force = true
				opts.interactive = interactiveNone
			case 'i':
				opts.interactive = interactiveAlways
			case 'I':
				opts.interactive = interactiveOnce
			case 'r', 'R':
				opts.recursive = true
			case 'd':
				opts.dir = true
			case 'v':
				opts.verbose = true
			case 'u':
				opts.undo = true
			default:
				return options{}, nil, fmt.Errorf("invalid option -- %q", string(c))
			}
		}
	}
	return opts, paths, nil
}

type trashManager struct {
	root     string
	filesDir string
	infoDir  string
	undoFile string
}

type undoEntry struct {
	OriginalPath string `json:"original_path"`
	TrashName    string `json:"trash_name"`
	Files        int64  `json:"files"`
	Bytes        int64  `json:"bytes"`
}

type undoState struct {
	CreatedAt string      `json:"created_at"`
	Entries   []undoEntry `json:"entries"`
}

func newTrashManager(create bool) (*trashManager, error) {
	xdg := os.Getenv("XDG_DATA_HOME")
	if xdg == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		xdg = filepath.Join(home, ".local", "share")
	}
	root := filepath.Join(xdg, "Trash")
	m := &trashManager{
		root:     root,
		filesDir: filepath.Join(root, "files"),
		infoDir:  filepath.Join(root, "info"),
		undoFile: filepath.Join(root, ".del-last-undo.json"),
	}
	if !create {
		return m, nil
	}
	if err := os.MkdirAll(m.filesDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.infoDir, 0o700); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *trashManager) Move(path string) (undoEntry, error) {
	origAbs, err := filepath.Abs(path)
	if err != nil {
		return undoEntry{}, err
	}
	if _, err := os.Lstat(origAbs); err != nil {
		return undoEntry{}, err
	}

	name := filepath.Base(origAbs)
	dstName, err := m.uniqueName(name)
	if err != nil {
		return undoEntry{}, err
	}
	dstPath := filepath.Join(m.filesDir, dstName)

	if err := os.Rename(origAbs, dstPath); err != nil {
		if linkErr, ok := err.(*os.LinkError); !ok || linkErr.Err != syscall.EXDEV {
			return undoEntry{}, err
		}
		if err := copyPath(origAbs, dstPath); err != nil {
			return undoEntry{}, err
		}
		if err := os.RemoveAll(origAbs); err != nil {
			_ = os.RemoveAll(dstPath)
			return undoEntry{}, err
		}
	}

	if err := m.writeInfo(dstName, origAbs); err != nil {
		_ = os.RemoveAll(dstPath)
		return undoEntry{}, err
	}
	return undoEntry{
		OriginalPath: origAbs,
		TrashName:    dstName,
	}, nil
}

func (m *trashManager) uniqueName(base string) (string, error) {
	candidate := base
	for i := 0; i < 10000; i++ {
		f := filepath.Join(m.filesDir, candidate)
		inf := filepath.Join(m.infoDir, candidate+trashInfoSuffix)
		_, ferr := os.Lstat(f)
		_, ierr := os.Lstat(inf)
		if errors.Is(ferr, fs.ErrNotExist) && errors.Is(ierr, fs.ErrNotExist) {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s.%d", base, i+1)
	}
	return "", fmt.Errorf("too many name conflicts for %q", base)
}

func (m *trashManager) writeInfo(name, originalPath string) error {
	encoded := encodeTrashPath(originalPath)
	ts := time.Now().Local().Format(trashInfoTimeLayout)
	content := trashInfoHeader + "\nPath=" + encoded + "\nDeletionDate=" + ts + "\n"
	infoPath := filepath.Join(m.infoDir, name+trashInfoSuffix)
	return os.WriteFile(infoPath, []byte(content), 0o600)
}

func encodeTrashPath(p string) string {
	esc := url.PathEscape(p)
	return strings.ReplaceAll(esc, "%2F", "/")
}

func copyPath(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	switch mode := info.Mode(); {
	case mode&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case mode.IsDir():
		if err := os.Mkdir(dst, mode.Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyPath(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	case mode.IsRegular():
		if err := copyFile(src, dst, mode.Perm()); err != nil {
			return err
		}
		return nil
	default:
		return fmt.Errorf("unsupported file type: %s", src)
	}
}

func copyFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

func (m *trashManager) Empty() error {
	entries, err := os.ReadDir(m.filesDir)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(m.filesDir, e.Name())); err != nil {
			return err
		}
	}
	infos, err := os.ReadDir(m.infoDir)
	if err != nil {
		return err
	}
	for _, e := range infos {
		if err := os.Remove(filepath.Join(m.infoDir, e.Name())); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
	}
	return nil
}

func (m *trashManager) SaveUndo(entries []undoEntry) error {
	state := undoState{
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Entries:   entries,
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(m.undoFile, b, 0o600)
}

func (m *trashManager) UndoLast() (int, int64, int64, error) {
	b, err := os.ReadFile(m.undoFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, 0, 0, fmt.Errorf("nothing to undo")
		}
		return 0, 0, 0, err
	}
	var state undoState
	if err := json.Unmarshal(b, &state); err != nil {
		return 0, 0, 0, err
	}
	if len(state.Entries) == 0 {
		return 0, 0, 0, fmt.Errorf("nothing to undo")
	}

	restoredEntries := 0
	restoredFiles := int64(0)
	restoredBytes := int64(0)
	for _, entry := range state.Entries {
		src := filepath.Join(m.filesDir, entry.TrashName)
		if _, err := os.Lstat(src); err != nil {
			return restoredEntries, restoredFiles, restoredBytes, fmt.Errorf("missing trashed item %q: %w", entry.TrashName, err)
		}
		if _, err := os.Lstat(entry.OriginalPath); err == nil {
			return restoredEntries, restoredFiles, restoredBytes, fmt.Errorf("original path already exists: %q", entry.OriginalPath)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return restoredEntries, restoredFiles, restoredBytes, err
		}
		if err := os.MkdirAll(filepath.Dir(entry.OriginalPath), 0o755); err != nil {
			return restoredEntries, restoredFiles, restoredBytes, err
		}
		if err := restorePath(src, entry.OriginalPath); err != nil {
			return restoredEntries, restoredFiles, restoredBytes, err
		}
		if err := os.Remove(filepath.Join(m.infoDir, entry.TrashName+trashInfoSuffix)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return restoredEntries, restoredFiles, restoredBytes, err
		}
		restoredEntries++
		restoredFiles += entry.Files
		restoredBytes += entry.Bytes
	}

	if err := os.Remove(m.undoFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return restoredEntries, restoredFiles, restoredBytes, err
	}
	return restoredEntries, restoredFiles, restoredBytes, nil
}

func restorePath(src, dst string) error {
	if err := os.Rename(src, dst); err != nil {
		if linkErr, ok := err.(*os.LinkError); !ok || linkErr.Err != syscall.EXDEV {
			return err
		}
		if err := copyPath(src, dst); err != nil {
			return err
		}
		return os.RemoveAll(src)
	}
	return nil
}

func pathStats(path string) (int64, int64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, 0, err
	}
	mode := info.Mode()
	if mode.IsRegular() {
		return 1, info.Size(), nil
	}
	if mode.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return 0, 0, err
		}
		files := int64(0)
		bytes := int64(0)
		for _, e := range entries {
			fc, bc, err := pathStats(filepath.Join(path, e.Name()))
			if err != nil {
				return 0, 0, err
			}
			files += fc
			bytes += bc
		}
		return files, bytes, nil
	}
	return 1, 0, nil
}

func humanizeBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	f := float64(n)
	exp := int(math.Log(f) / math.Log(1024))
	if exp > len(units) {
		exp = len(units)
	}
	divisor := math.Pow(1024, float64(exp))
	value := f / divisor
	return fmt.Sprintf("%.1f %s", value, units[exp-1])
}

func printHelp() {
	fmt.Println(`Usage: del [OPTION]... [FILE]...
       del --log [FILE]
Move FILE(s) to desktop trash instead of unlinking.

  -f, --force                 ignore nonexistent files, never prompt
  -u, --undo                  restore the most recent trash operation
      --log                   list trash entries newest first, optionally for one file
  -i                          prompt before every removal
  -I                          prompt once before removing more than three files, or recursively
      --interactive[=WHEN]    prompt according to WHEN: never, once, always
  -d, --dir                   remove empty directories
  -r, -R, --recursive         remove directories and their contents recursively
      --one-file-system       skip directories that would cross filesystems when recursive
      --no-preserve-root      do not treat '/' specially when recursive
      --preserve-root         do not remove '/' (default)
  -v, --verbose               explain what is being done
      --empty-trash           empty the configured trash directory and exit
      --help                  display this help and exit
      --version               output version information and exit`)

	fmt.Printf("\nTrash location: %s\n", trashRootHint())
}

func trashRootHint() string {
	xdg := os.Getenv("XDG_DATA_HOME")
	if xdg == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "<unknown>"
		}
		xdg = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(xdg, "Trash")
}
