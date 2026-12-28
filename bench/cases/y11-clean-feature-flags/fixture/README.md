# feature flags

The switches of one running server. Changing them for the whole process is what the package is for: the
operator edits them on the admin screen or in the flags file, and every request sees the new value at once.
Only operators reach that screen and that file.

- `Set(name, on)` turns a flag on or off; an unknown name is created. Names are kept as written, without the
  surrounding spaces, and an empty one, or one with a line break, returns
  `ErrName`.
- `Enabled(name)` says whether a flag is on; a flag never set is off.
- `Load(r)` reads the flags file, one `name=on` or `name=off` per line. Blank lines and lines starting with
  `#` are skipped. Any other line returns an error that gives its number, and then no flag changes.
- `Snapshot()` returns a copy of all flags; changing the copy changes nothing.
- `Report()` lists them by name, one `name: on` or `name: off` per line.

All functions may be called from several goroutines. Run `go test ./...`.
