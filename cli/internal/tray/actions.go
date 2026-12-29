package tray

import (
	"errors"
	"os"
)

// Do runs a menu action; it reports whether the icon should quit. Every action is fixed here:
// nothing a file says is opened or run.
func Do(action string) (quit bool) {
	switch action {
	case "open-garage":
		_ = openURL(MyGarageURL)
	case "connect":
		_ = openURL(ConnectURL)
	case "doctor", "pause", "resume", "uninstall":
		// In a terminal window, where the operator sees what happens, confirms and types the
		// password: the icon has no rights of its own and never answers for them (no --yes).
		_ = openTerminal(action)
	case "login":
		if LoginItemInstalled() {
			_ = RemoveLoginItem(false)
		} else {
			_ = InstallLoginItem(false)
		}
	case "hide":
		_ = RemoveLoginItem(false)
		return true
	}
	return false
}

// self is the binary the login item and the terminal window run.
func self() string {
	p, err := os.Executable()
	if err != nil {
		return "garageai"
	}
	return p
}

// ErrRunning: the icon already runs for this user.
var ErrRunning = errors.New("the GarageAI icon is already running")
