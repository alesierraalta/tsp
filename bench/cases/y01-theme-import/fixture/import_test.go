package themepack

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func pack(t *testing.T, entries ...string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for i := 0; i < len(entries); i += 2 {
		file, err := writer.Create(entries[i])
		if err != nil {
			t.Fatal(err)
		}
		file.Write([]byte(entries[i+1]))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestImportSavesTheFiles(t *testing.T) {
	dir := t.TempDir()
	saved, err := Import(dir, pack(t, "css/", "", "css/site.css", "body{}"))
	if err != nil || len(saved) != 1 {
		t.Fatal(saved, err)
	}
	content, _ := os.ReadFile(filepath.Join(dir, "css", "site.css"))
	if string(content) != "body{}" {
		t.Fatalf("content = %q", content)
	}
}

func TestImportRefusesWhatIsNotAZip(t *testing.T) {
	if _, err := Import(t.TempDir(), []byte("hello")); err == nil {
		t.Fatal("no error")
	}
}

func TestReadManifest(t *testing.T) {
	manifest, err := ReadManifest(pack(t, "theme.json", `{"name":"Dusk","version":"2.0"}`))
	if err != nil || manifest.Name != "Dusk" {
		t.Fatal(manifest, err)
	}
	if _, err := ReadManifest(pack(t, "a.txt", "a")); !errors.Is(err, ErrNoManifest) {
		t.Fatal(err)
	}
}

func TestSummary(t *testing.T) {
	got := Summary(Manifest{Name: "Dusk", Version: "2.0"}, []string{"a", "b", "c"})
	if got != "Dusk 2.0: 3 files" {
		t.Fatal(got)
	}
}
