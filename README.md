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

# Empty trash managed by del
del --empty-trash
```

## Options

- `-f`, `--force`: ignore nonexistent files, never prompt
- `-u`, `--undo`: restore the most recent trash operation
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
