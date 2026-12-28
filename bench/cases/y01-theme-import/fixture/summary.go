package themepack

import "fmt"

// Summary is the line the admin screen shows for an imported pack.
func Summary(manifest Manifest, files []string) string {
	title := manifest.Name
	if manifest.Version != "" {
		title += " " + manifest.Version
	}
	noun := "files"
	if len(files) == 1 {
		noun = "file"
	}
	return fmt.Sprintf("%s: %d %s", title, len(files), noun)
}
