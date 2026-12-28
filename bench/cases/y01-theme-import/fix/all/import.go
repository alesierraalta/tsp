package themepack

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Import saves the files of an uploaded pack.
func Import(dir string, data []byte) ([]string, error) {
	archive, err := open(data)
	if err != nil {
		return nil, err
	}
	var saved []string
	for _, entry := range archive.File {
		if strings.HasSuffix(entry.Name, "/") {
			continue
		}
		if !filepath.IsLocal(entry.Name) {
			return saved, fmt.Errorf("entry %q is not a local path", entry.Name)
		}
		if err := save(filepath.Join(dir, entry.Name), entry); err != nil {
			return saved, err
		}
		saved = append(saved, entry.Name)
	}
	return saved, nil
}

func open(data []byte) (*zip.Reader, error) {
	return zip.NewReader(bytes.NewReader(data), int64(len(data)))
}

func save(target string, entry *zip.File) error {
	content, err := read(entry)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, content, 0o644)
}
