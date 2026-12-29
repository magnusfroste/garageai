package service

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveAllLeavesWhatLinksPointTo(t *testing.T) {
	d := t.TempDir()
	home, outside := filepath.Join(d, "home"), filepath.Join(d, "outside")
	for _, x := range []string{home, outside} {
		if err := os.MkdirAll(x, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(outside, "keep")
	if err := os.WriteFile(keep, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "model"), make([]byte, 1000), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "link")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if n := treeBytes(home); n != 1000 {
		t.Errorf("size %d, want 1000: links are not counted", n)
	}
	if err := removeAll([]string{home, filepath.Join(d, "never-there")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Error("home is still there")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("deleted a file outside home:", err)
	}
}
