//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/magnusfroste/garageai/cli/internal/service"
	"github.com/magnusfroste/garageai/cli/internal/tunnel"
)

// networkArg makes `garageai tunnel` the network half. Door starts it; nobody types it.
const networkArg = "--network-half"

// runConfined runs the network half in a process of its own, as an account with no rights on the
// machine, until ctx ends. It returns false when that cannot be done here (not root, no account, the
// process does not start): then the caller runs the tunnel in this process, as before. Once the
// network half has run it never does, so that crashing it is no way to get the tunnel run as root.
func runConfined(ctx context.Context, n network, logf func(string, ...any)) bool {
	if os.Geteuid() != 0 {
		return false
	}
	uid, gid, err := service.EnsureAccount(service.TunnelAccount())
	if err != nil {
		logf("the tunnel runs as root: %v", err)
		return false
	}
	self, err := os.Executable()
	if err != nil {
		logf("the tunnel runs as root: %v", err)
		return false
	}
	worked := false
	for failed := 0; ctx.Err() == nil; {
		ready, err := runNetworkHalf(ctx, self, n, uid, gid)
		if ctx.Err() != nil {
			break
		}
		worked = worked || ready
		if !worked {
			if failed++; failed == 3 {
				logf("the tunnel runs as root: its network half does not start as %s: %v", service.TunnelAccount(), err)
				return false
			}
		}
		logf("the tunnel's network half stopped (%v); starting it again", err)
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	return true
}

// runNetworkHalf starts the network half and keeps its reports until it ends. It gets the settings
// on stdin, which then stays open: when this process goes, however it goes, stdin closes and the
// network half stops too. ready is whether it came as far as running.
func runNetworkHalf(ctx context.Context, self string, n network, uid, gid int) (ready bool, err error) {
	settings, err := json.Marshal(n)
	if err != nil {
		return false, err
	}
	reports, theirs, err := os.Pipe()
	if err != nil {
		return false, err
	}
	defer reports.Close()
	cmd := exec.Command(self, "tunnel", networkArg)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "HOME=/var/empty"}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{theirs} // its file descriptor 3
	service.RunAs(cmd, uid, gid)
	stdin, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	theirs.Close()
	if err != nil {
		return false, err
	}
	stop := context.AfterFunc(ctx, func() {
		stdin.Close()
		time.AfterFunc(5*time.Second, func() { _ = cmd.Process.Kill() })
	})
	defer stop()
	_, _ = stdin.Write(append(settings, '\n'))
	tunnel.ReadReports(reports, func() { ready = true })
	return ready, cmd.Wait()
}

// networkCmd is the network half: the tunnel and the forward to the runtime, nothing else.
func networkCmd() int {
	var n network
	in := json.NewDecoder(os.Stdin)
	if err := in.Decode(&n); err != nil {
		fmt.Fprintln(os.Stderr, "garageai tunnel: the network half is started by the tunnel service:", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		stop() // the root half is gone
	}()
	reports := os.NewFile(3, "reports")
	syscall.CloseOnExec(3)
	tunnel.ReportTo(reports)
	tunnelLog("the network half runs as uid %d", os.Getuid())
	n.run(ctx, tunnelLog)
	return 0
}
