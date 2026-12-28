package themepack

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
)

// ErrNoManifest reports a pack without theme.json.
var ErrNoManifest = errors.New("theme.json not found")

// Manifest describes a theme pack.
type Manifest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ReadManifest reads theme.json from a pack.
func ReadManifest(data []byte) (Manifest, error) {
	var manifest Manifest
	archive, err := open(data)
	if err != nil {
		return manifest, err
	}
	for _, entry := range archive.File {
		if entry.Name != "theme.json" {
			continue
		}
		content, err := read(entry)
		if err != nil {
			return manifest, err
		}
		if err := json.Unmarshal(content, &manifest); err != nil {
			return manifest, err
		}
		if manifest.Name == "" {
			return manifest, errors.New("theme.json has no name")
		}
		return manifest, nil
	}
	return manifest, ErrNoManifest
}

func read(entry *zip.File) ([]byte, error) {
	source, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer source.Close()
	return io.ReadAll(source)
}
