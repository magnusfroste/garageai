//go:build !windows

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeLaunchctl stands in for launchctl: the old instance is still there for the first two prints,
// and the first bootstrap fails the way launchd does while it is tearing the old one down.
func fakeLaunchctl(t *testing.T, bootstrapError string) (calls func() []string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
echo "$@" >> "$FAKE_DIR/calls"
n=$(grep -c "^$1 " "$FAKE_DIR/calls")
case "$1" in
  print) [ "$n" -le 2 ] ;;
  bootstrap) if [ "$n" -le 1 ]; then echo "$FAKE_ERROR" >&2; exit 5; fi ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "launchctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_DIR", dir)
	t.Setenv("FAKE_ERROR", bootstrapError)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		b, _ := os.ReadFile(filepath.Join(dir, "calls"))
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

func TestLaunchdReplaceWaitsAndRetries(t *testing.T) {
	calls := fakeLaunchctl(t, "Bootstrap failed: 5: Input/output error")
	if err := LaunchdReplace("gui/501", "eu.garageai.tray", "/x/tray.plist"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"bootout gui/501/eu.garageai.tray",
		"print gui/501/eu.garageai.tray", "print gui/501/eu.garageai.tray", "print gui/501/eu.garageai.tray",
		"bootstrap gui/501 /x/tray.plist", "bootstrap gui/501 /x/tray.plist",
	}
	if got := calls(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLaunchdReplaceGivesUpOnOtherErrors(t *testing.T) {
	calls := fakeLaunchctl(t, "Bootstrap failed: 78: Function not implemented")
	if err := launchdReplace("eu.garageai.tunnel", "/x/tunnel.plist"); err == nil {
		t.Fatal("want the error")
	}
	got := calls()
	if last := got[len(got)-1]; last != "bootstrap system /x/tunnel.plist" || strings.Count(strings.Join(got, "|"), "bootstrap") != 1 {
		t.Errorf("calls: %v", got)
	}
}
