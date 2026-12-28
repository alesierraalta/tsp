# build sweep

A command-line helper a developer runs in their own project to delete generated files. Taking a glob is the
point: the developer types which files go, and every match is deleted, whatever it is called.

- `toPattern(glob)`: `*` matches any run of characters, including none and a leading dot; `?` matches exactly
  one character. Every other character means itself. The glob must cover the whole name. An empty glob throws
  `RangeError`.
- `matching(dir, glob)` returns the names of the files directly in `dir` that match, sorted. Folders are
  never matched and nothing below them is visited, so a glob with `/` matches nothing.
- `sweep(dir, glob, { dryRun })` deletes the matching files and returns their names. With `dryRun` it only
  returns them.
- `summary(names, dryRun)` is what the command prints, such as `removed 2 files` or `would remove 1 file`.

Run `node --test`.
