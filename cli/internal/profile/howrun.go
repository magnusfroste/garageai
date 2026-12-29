package profile

import (
	"path/filepath"
	"strings"
)

// HowRun says how a runtime process is kept alive: by the system (a service), by a user's login
// session (a LaunchAgent, which stops at logout), or by a terminal window (which stops when the
// window closes). Walks up the parents a few steps.
type HowRun struct {
	Service  bool   // started by launchd (pid 1) or systemd as a system service
	UserSess bool   // macOS: a launchd user agent (parent pid 1, run by a person's account)
	Terminal string // the shell or terminal app it runs under, "" if none
}

var shells = map[string]bool{"zsh": true, "bash": true, "sh": true, "fish": true, "login": true, "tmux": true, "screen": true,
	"Terminal": true, "iTerm2": true, "WezTerm": true, "alacritty": true, "kitty": true, "gnome-terminal-server": true, "konsole": true, "sshd": true, "sshd-session": true}

func howRun(pid int) HowRun {
	h := HowRun{}
	ppid, pcmd := parentOf(pid)
	if ppid <= 1 {
		if ppid == 1 {
			h.Service, h.UserSess = launchedAs(processUID(pid))
		}
		return h
	}
	cur := ppid
	cmd := pcmd
	for i := 0; i < 5 && cur > 1; i++ {
		base := filepath.Base(strings.Fields(cmd + " ")[0])
		if shells[base] {
			h.Terminal = base
			return h
		}
		cur, cmd = parentOf(cur)
	}
	return h
}

// launchedAs tells a system service from a login session by the uid a launchd job runs as. macOS
// gives people 501 and up; root and service accounts are below, Runner's own among them (Door
// v1.9.0 took that one for a login session: garage-m1 and garage-m4, 2026-12-29). -1 is unknown.
func launchedAs(uid int) (service, userSession bool) {
	return uid >= 0 && uid < 501, uid >= 501
}
