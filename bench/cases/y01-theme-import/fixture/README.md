# theme pack

Installs the theme packs a shop owner uploads from the admin screen. A pack is a zip file.

- `Import(dir, data)` saves the files of the pack, starting from `dir`, and returns their names in the order
  the archive lists them. Folder entries are skipped, and folders a file needs are created. A file that is
  already there is replaced. Data that is not a zip file is an error. It stops at the first error, and what
  was saved before it stays.
- `ReadManifest(data)` reads `theme.json` from the pack. A pack without it returns `ErrNoManifest`, and a
  manifest without a `name` is an error.
- `Summary(manifest, files)` is the line the admin screen shows, such as `Dusk 2.0: 3 files`. The version is
  left out when the manifest has none.

Run `go test ./...`.
