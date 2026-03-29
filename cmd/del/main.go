package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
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

	trash, err := newTrashManager()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize trash: %v\n", err)
		os.Exit(1)
	}

	if opts.emptyTrash {
		if len(paths) > 0 {
			fmt.Fprintln(os.Stderr, "--empty-trash cannot be combined with paths")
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

		if err := trash.Move(t.path); err != nil {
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
	}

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
	opts := options{preserveRoot: true}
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
}

func newTrashManager() (*trashManager, error) {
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
	}
	if err := os.MkdirAll(m.filesDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.infoDir, 0o700); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *trashManager) Move(path string) error {
	origAbs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(origAbs); err != nil {
		return err
	}

	name := filepath.Base(origAbs)
	dstName, err := m.uniqueName(name)
	if err != nil {
		return err
	}
	dstPath := filepath.Join(m.filesDir, dstName)

	if err := os.Rename(origAbs, dstPath); err != nil {
		if linkErr, ok := err.(*os.LinkError); !ok || linkErr.Err != syscall.EXDEV {
			return err
		}
		if err := copyPath(origAbs, dstPath); err != nil {
			return err
		}
		if err := os.RemoveAll(origAbs); err != nil {
			_ = os.RemoveAll(dstPath)
			return err
		}
	}

	if err := m.writeInfo(dstName, origAbs); err != nil {
		_ = os.RemoveAll(dstPath)
		return err
	}
	return nil
}

func (m *trashManager) uniqueName(base string) (string, error) {
	candidate := base
	for i := 0; i < 10000; i++ {
		f := filepath.Join(m.filesDir, candidate)
		inf := filepath.Join(m.infoDir, candidate+".trashinfo")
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
	ts := time.Now().Local().Format("2006-01-02T15:04:05")
	content := "[Trash Info]\nPath=" + encoded + "\nDeletionDate=" + ts + "\n"
	infoPath := filepath.Join(m.infoDir, name+".trashinfo")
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

func printHelp() {
	fmt.Println(`Usage: del [OPTION]... [FILE]...
Move FILE(s) to desktop trash instead of unlinking.

  -f, --force                 ignore nonexistent files, never prompt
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
