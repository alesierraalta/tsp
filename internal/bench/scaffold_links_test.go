package bench

import (
	"os"
	"path/filepath"
	"testing"
)

func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func copied(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	if err := copyTree(src, dst); err != nil {
		t.Fatalf("copyTree: %v", err)
	}
	return dst
}

func wantDropped(t *testing.T, dst string, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dst, name)); !os.IsNotExist(err) {
			t.Errorf("%s was copied (err %v), want it dropped", name, err)
		}
	}
}

func TestCopyTreeDropsAChainThatEscapesThroughARelativeLink(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	symlink(t, filepath.Join("..", filepath.Base(outside), "secret.txt"), filepath.Join(src, "esc"))
	symlink(t, "esc", filepath.Join(src, "chain"))
	wantDropped(t, copied(t, src), "esc", "chain")
}

func TestCopyTreeNeverKeepsALinkThatDanglesInTheCopy(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "real.txt"), []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Join(src, "real.txt"), filepath.Join(src, "l2"))
	symlink(t, "l2", filepath.Join(src, "l1"))
	wantDropped(t, copied(t, src), "l1", "l2")
}

func TestCopyTreeKeepsAChainThatEndsInsideTheTree(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "dir", "key"), []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlink(t, "dir", filepath.Join(src, "alias"))
	symlink(t, "alias/key", filepath.Join(src, "second"))
	symlink(t, "second", filepath.Join(src, "first"))
	dst := copied(t, src)
	for _, name := range []string{"first", "second", "alias/key"} {
		if b, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(b) != "k" {
			t.Errorf("reading %s in the copy: %q, %v", name, b, err)
		}
	}
}

// `sub/up` stays inside, but `..` after it is taken from where it leads, not from the text of the path.
func TestCopyTreeResolvesDotDotAfterFollowingALink(t *testing.T) {
	src := t.TempDir()
	if err := os.Mkdir(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlink(t, "..", filepath.Join(src, "sub", "up"))
	symlink(t, "sub/up/..", filepath.Join(src, "out"))
	symlink(t, "out/"+filepath.Base(src), filepath.Join(src, "through"))
	dst := copied(t, src)
	wantDropped(t, dst, "out", "through")
	if _, err := os.Lstat(filepath.Join(dst, "sub", "up")); err != nil {
		t.Errorf("sub/up was dropped: %v", err)
	}
}

func TestCopyTreeDropsACycleOfLinks(t *testing.T) {
	src := t.TempDir()
	symlink(t, "b", filepath.Join(src, "a"))
	symlink(t, "a", filepath.Join(src, "b"))
	symlink(t, "self/self", filepath.Join(src, "self"))
	wantDropped(t, copied(t, src), "a", "b", "self")
}
