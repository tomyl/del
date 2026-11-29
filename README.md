# del

`del` moves files and directories to your desktop trash instead of permanently deleting them.

## Features

- Safe-by-default: prompts before every removal unless you override it.
- Moves items to XDG trash (`$XDG_DATA_HOME/Trash` or `~/.local/share/Trash`).
- Supports recursive directory trashing.
- Prints a final summary with file count and total bytes moved.
- Supports undo of the most recent trash operation.

## Build

```bash
go build -o del .
```

## Usage

```bash
del [OPTION]... [FILE]...
```

### Common examples

```bash
# Prompt before removing each file (default behavior)
del file1.txt file2.txt

# Disable prompts
del -f file1.txt file2.txt

# Remove a directory recursively
del -r mydir

# Undo the last successful trash operation
del --undo

# List entries in the desktop trash, newest first
del --log

# Show trash entries for one original path
del --log file1.txt

# Empty trash managed by del
del --empty-trash
```

## Options

- `-f`, `--force`: ignore nonexistent files, never prompt
- `-u`, `--undo`: restore the most recent trash operation
- `--log [FILE]` lists entries newest first with their IDs, trash times, stored modification times, and sizes in bytes. Times use local `YYYY-MM-DD HH:MM:SS` format. Without a file, it shows the original path for each entry and lists each trashed directory as one entry. With a file, it also finds copies of that path inside trashed directories. The list comes from the shared desktop trash, so it can include entries from `bak` and other apps.
- `-i`: prompt before every removal
- `-I`: prompt once before removing more than three files, or recursively
- `--interactive[=WHEN]`: prompt according to `never`, `once`, `always`
- `-d`, `--dir`: remove empty directories
- `-r`, `-R`, `--recursive`: remove directories and contents recursively
- `--one-file-system`: skip directories that cross filesystems when recursive
- `--no-preserve-root`: do not treat `/` specially when recursive
- `--preserve-root`: do not remove `/` (default)
- `-v`, `--verbose`: explain what is being done
- `--empty-trash`: empty the configured trash directory and exit
- `--help`: show help
- `--version`: show version

## Notes

- Undo only restores the most recent operation.
- Undo fails if original paths already exist.
- The final summary reports file count and size in human-readable units.
