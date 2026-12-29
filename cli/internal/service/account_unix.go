//go:build !windows

package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
)

// The accounts Runner and the tunnel's network half run as: no password, no shell, no home, and a
// group of their own. Not "staff" on macOS: home directories there are readable by staff.
func accountName(role string) string {
	if runtime.GOOS == "darwin" {
		return "_garageai" + role // macOS marks service accounts with an underscore
	}
	return "garageai-" + role
}

func RunnerAccount() string { return accountName("runner") }
func TunnelAccount() string { return accountName("tunnel") }

// EnsureAccount returns the service account's ids, creating it first when it does not exist. Must
// run as root.
func EnsureAccount(name string) (uid, gid int, err error) {
	if uid, gid, err = lookupAccount(name); err == nil {
		return uid, gid, nil
	}
	var missing user.UnknownUserError
	if !errors.As(err, &missing) {
		return 0, 0, err // there is one, and it is not usable: never overwrite an account
	}
	if runtime.GOOS == "darwin" {
		err = createDarwinAccount(name)
	} else {
		err = run("useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent",
			"--shell", "/usr/sbin/nologin", "--comment", "GarageAI Door", name)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("create the account %s: %w", name, err)
	}
	return lookupAccount(name)
}

func lookupAccount(name string) (uid, gid int, err error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil || uid <= 0 || gid <= 0 || runtime.GOOS == "darwin" && gid == 20 {
		return 0, 0, fmt.Errorf("the account %s has uid %s and gid %s: not a service account", name, u.Uid, u.Gid)
	}
	return uid, gid, nil
}

// createDarwinAccount makes the group and the user with dscl, with one free id for both from
// 450-499, the range Apple leaves to others' service accounts.
func createDarwinAccount(name string) error {
	id := ""
	for n := 499; n >= 450; n-- {
		s := strconv.Itoa(n)
		_, uerr := user.LookupId(s)
		_, gerr := user.LookupGroupId(s)
		if uerr != nil && gerr != nil {
			id = s
			break
		}
	}
	if id == "" {
		return errors.New("no free id between 450 and 499")
	}
	g, u := "/Groups/"+name, "/Users/"+name
	for _, args := range [][]string{
		{"-create", g}, {"-create", g, "PrimaryGroupID", id}, {"-create", g, "RealName", "GarageAI Door"}, {"-create", g, "Password", "*"},
		{"-create", u}, {"-create", u, "PrimaryGroupID", id}, {"-create", u, "UserShell", "/usr/bin/false"},
		{"-create", u, "NFSHomeDirectory", "/var/empty"}, {"-create", u, "RealName", "GarageAI Door"},
		{"-create", u, "IsHidden", "1"}, {"-create", u, "Password", "*"},
		{"-create", u, "UniqueID", id}, // last: without it the account does not exist to the system
	} {
		if err := run("dscl", append([]string{"."}, args...)...); err != nil {
			_ = run("dscl", ".", "-delete", u)
			_ = run("dscl", ".", "-delete", g)
			return err
		}
	}
	return nil
}

// RemoveAccount deletes an account EnsureAccount made. Nothing may run as it any more.
func RemoveAccount(name string) error {
	if _, _, err := lookupAccount(name); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		if err := run("dscl", ".", "-delete", "/Users/"+name); err != nil {
			return err
		}
		err := run("dscl", ".", "-delete", "/Groups/"+name)
		_ = run("dscacheutil", "-flushcache") // else the system may go on knowing the account a while
		return err
	}
	return run("userdel", name) // and its group, which has no one else
}

// RunAs makes cmd run as the account, with no other groups.
func RunAs(cmd *exec.Cmd, uid, gid int) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
}

// ownTree gives dir and everything in it to uid:gid. Only when dir itself is not theirs yet, and dir
// goes last: once the account owns the tree it could plant a link in it, so root never walks it
// again to hand out files. Links are not followed, and os.Root keeps the walk inside dir.
func ownTree(dir string, uid, gid int) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !fi.IsDir() || !ok {
		return fmt.Errorf("%s is not a directory", dir)
	} else if int(st.Uid) == uid {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	err = fs.WalkDir(root.FS(), ".", func(p string, _ fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		return root.Lchown(filepath.FromSlash(p), uid, gid)
	})
	if err != nil {
		return err
	}
	return os.Lchown(dir, uid, gid)
}

// prepareRunnerAccount makes Runner's account and gives it what it writes: its home (the model
// cache) and, on macOS, its log, which launchd opens as that user.
func prepareRunnerAccount() error {
	uid, gid, err := EnsureAccount(RunnerAccount())
	if err != nil {
		return err
	}
	if err := ownTree(RunnerHome(), uid, gid); err != nil {
		return err
	}
	if runtime.GOOS != "darwin" {
		return nil
	}
	return ownLog(uid, gid)
}

// releaseRunnerHome undoes prepareRunnerAccount for a Runner that goes back to running as root.
func releaseRunnerHome() {
	_ = ownTree(RunnerHome(), 0, 0)
	if runtime.GOOS == "darwin" {
		_ = ownLog(0, 0)
	}
}

func ownLog(uid, gid int) error {
	f, err := os.OpenFile(runnerLogPath, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Chown(uid, gid)
}
