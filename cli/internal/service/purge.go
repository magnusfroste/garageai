package service

import (
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"time"
)

// What `garageai uninstall` leaves on purpose, because it is large or the operator's to keep:
// Runner's program and models, its account, and the logs. `--purge` deletes it.

// runnerFiles are Runner's program and its home with the downloaded models.
func runnerFiles() []string { return []string{RunnerPath(), RunnerVersionPath(), RunnerHome()} }

func logFiles() []string {
	if runtime.GOOS == "windows" {
		return []string{WindowsLogPath()}
	}
	return []string{logPath, tunnelLogPath, runnerLogPath}
}

// RunnerDiskGB is how much disk Runner's home (its models) takes, 0 when there is none.
func RunnerDiskGB() float64 { return float64(treeBytes(RunnerHome())) / 1e9 }

func treeBytes(dir string) (n int64) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, e := d.Info(); e == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// Purge deletes what Remove and RemoveRunner leave. Runner must be removed first. Must run as root.
func Purge() error {
	waitRunnerGone()
	err := removeAll(append(runnerFiles(), logFiles()...))
	if a := RunnerAccount(); a != "" && accountExists(a) { // not there when Runner never left root
		if e := RemoveAccount(a); e != nil && err == nil {
			err = fmt.Errorf("the account %s is left: %w", a, e)
		}
	}
	os.Remove(filepath.Dir(RunnerPath())) // only when empty
	return err
}

func accountExists(name string) bool {
	_, err := user.Lookup(name)
	return err == nil
}

// removeAll deletes every path, links themselves and not what they point to, and returns the first error.
func removeAll(paths []string) (first error) {
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// waitRunnerGone: launchctl bootout returns before the process has ended, and an account or a home
// still in use cannot be deleted cleanly.
func waitRunnerGone() {
	if runtime.GOOS != "darwin" {
		return
	}
	for i := 0; i < 50 && run("launchctl", "print", "system/eu.garageai.runner") == nil; i++ {
		time.Sleep(200 * time.Millisecond)
	}
}
