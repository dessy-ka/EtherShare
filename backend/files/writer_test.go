package files

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyAcrossVolumesAndOverwrite(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.tmp")
	dst := filepath.Join(dir, "dst.txt")
	os.WriteFile(src, []byte("new"), 0o600)
	os.WriteFile(dst, []byte("old"), 0o600)
	if err := copyAcrossVolumes(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "new" {
		t.Fatalf("dst = %q", b)
	}
	if _, err := os.Stat(dst + TempFileSuffix); !os.IsNotExist(err) {
		t.Fatal("leftover part file")
	}
}

func TestFinalizeOverwriteKeepsOldUntilReplaced(t *testing.T) {
	dest, tmp := t.TempDir(), t.TempDir()
	w, _ := NewSafeWriter(dest, tmp, nil)
	os.WriteFile(filepath.Join(dest, "a.txt"), []byte("old"), 0o644)
	tf, _, err := w.CreateTempFile("t1", 1, "a.txt", false)
	if err != nil {
		t.Fatal(err)
	}
	tf.Write([]byte("new"))
	p, err := tf.Finalize("overwrite")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "new" {
		t.Fatalf("got %q", b)
	}
}
