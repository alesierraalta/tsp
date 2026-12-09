package pdfgen

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRenderWritesViaTempFileAndRename(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "statement.html")
	if err := os.WriteFile(source, []byte("<html>ok</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "statement.pdf")
	if err := os.WriteFile(target, []byte("%PDF-old"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Renderer that fails after writing partial/invalid output to --output.
	script := filepath.Join(dir, "render.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nout=\"\"\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = \"--output\" ]; then out=\"$2\"; shift 2; else shift; fi\ndone\nprintf 'half' > \"$out\"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	runner, err := New(script)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Render(context.Background(), source, target); err == nil {
		t.Fatal("expected Render to fail when renderer exits non-zero")
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "%PDF-old" {
		t.Fatalf("target was overwritten before rename: got %q, want %q", string(got), "%PDF-old")
	}
}

func TestRenderRefusesSymlinkSource(t *testing.T) {
	dir := t.TempDir()
	realSource := filepath.Join(dir, "real.html")
	if err := os.WriteFile(realSource, []byte("<html>ok</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	symSource := filepath.Join(dir, "sym.html")
	if err := os.Symlink(realSource, symSource); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "render.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nout=\"\"\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = \"--output\" ]; then out=\"$2\"; shift 2; else shift; fi\ndone\nprintf '%%PDF-1.4\\n' > \"$out\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner, err := New(script)
	if err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(dir, "out.pdf")
	if err := runner.Render(context.Background(), symSource, target); err == nil {
		t.Fatal("expected Render to refuse symlink source")
	}

	if err := runner.Render(context.Background(), realSource, target); err != nil {
		t.Fatalf("Render regular source: %v", err)
	}
}
