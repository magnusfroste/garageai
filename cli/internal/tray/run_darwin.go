//go:build darwin

package tray

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The macOS menu-bar item: AppKit called from Go through purego, with no C and no cgo, so Door
// stays cross-compiled from Linux (spikes/tray-purego). AppKit must run on the main thread, which
// is where main.main starts; LockOSThread in init keeps the main goroutine there.

func init() { runtime.LockOSThread() }

func sel(name string) objc.SEL { return objc.RegisterName(name) }

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func nsString(s string) objc.ID {
	return class("NSString").Send(sel("stringWithUTF8String:"), s)
}

type darwinUI struct {
	version  string
	app      objc.ID
	item     objc.ID
	menu     objc.ID
	delegate objc.ID
	items    []Item // the menu on screen: a click's tag is an index into it
	text     string // the menu's text, to skip redrawing an unchanged menu
	unlock   func()
	watch    *binWatch
}

var ui *darwinUI

// symbols are SF Symbols, template images that follow light and dark menu bars: a garage (macOS 13+;
// the door opens while serving), then the circles of macOS 11 and 12. The first that exists is shown.
var symbols = map[Level][]string{
	NotConnected: {"door.garage.closed", "circle.dashed"},
	Live:         {"door.garage.closed", "bolt.horizontal.circle"},
	Serving:      {"door.garage.open", "bolt.horizontal.circle.fill"},
	Paused:       {"door.garage.closed", "pause.circle"},
	Problem:      {"door.garage.closed.trianglebadge.exclamationmark", "exclamationmark.triangle"},
	Offline:      {"door.garage.closed.trianglebadge.exclamationmark", "bolt.slash.circle"},
}

// dimmed: the states in which the garage does not answer buyers show a greyed icon.
var dimmed = map[Level]bool{NotConnected: true, Paused: true, Offline: true}

// Run shows the item and returns only on error; quitting ends the process.
func Run(version string) error {
	if os.Getenv(restartEnv) == "1" {
		// Door before v1.9.1 put this binary in the old icon's process, where it would not be shown.
		os.Unsetenv(restartEnv)
		fmt.Fprintln(os.Stderr, "GarageAI icon: could not start in a new process:", startFresh(binary()))
	}
	unlock, err := lockWait()
	if err != nil {
		return err
	}
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
		return fmt.Errorf("could not load AppKit: %w", err)
	}
	delegateClass, err := objc.RegisterClass("GarageAITrayTarget", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
		{Cmd: sel("clicked:"), Fn: func(self objc.ID, _ objc.SEL, sender objc.ID) {
			ui.click(objc.Send[int](sender, sel("tag")))
		}},
		{Cmd: sel("tick:"), Fn: func(self objc.ID, _ objc.SEL, _ objc.ID) {
			ui.refresh()
		}},
	})
	if err != nil {
		return err
	}
	pool := class("NSAutoreleasePool").Send(sel("new"))
	app := class("NSApplication").Send(sel("sharedApplication"))
	app.Send(sel("setActivationPolicy:"), 1) // accessory: no Dock icon, no app menu
	item := class("NSStatusBar").Send(sel("systemStatusBar")).Send(sel("statusItemWithLength:"), float64(-1))
	item.Send(sel("retain"))
	menu := class("NSMenu").Send(sel("new"))
	menu.Send(sel("setAutoenablesItems:"), false)
	item.Send(sel("setMenu:"), menu)
	ui = &darwinUI{version: version, app: app, item: item, menu: menu, delegate: objc.ID(delegateClass).Send(sel("new")),
		unlock: unlock, watch: newBinWatch(binary())}
	defer func() { ui.unlock() }()
	ui.refresh()
	class("NSTimer").Send(sel("scheduledTimerWithTimeInterval:target:selector:userInfo:repeats:"),
		float64(5), ui.delegate, sel("tick:"), objc.ID(0), true)
	pool.Send(sel("drain"))
	app.Send(sel("run"))
	return nil
}

func (u *darwinUI) refresh() {
	if u.watch.replaced(time.Now()) {
		u.restart()
	}
	m := Build(Load(time.Now(), u.version))
	button := u.item.Send(sel("button"))
	var img objc.ID
	for _, name := range symbols[m.Level] {
		if img = class("NSImage").Send(sel("imageWithSystemSymbolName:accessibilityDescription:"),
			nsString(name), nsString("GarageAI: "+m.Level.String())); img != 0 {
			break
		}
	}
	if img != 0 {
		img.Send(sel("setTemplate:"), true)
		button.Send(sel("setImage:"), img)
		button.Send(sel("setAppearsDisabled:"), dimmed[m.Level])
	} else {
		button.Send(sel("setTitle:"), nsString("GarageAI")) // macOS 10.15 and older: no SF Symbols
	}
	button.Send(sel("setToolTip:"), nsString(m.Tooltip))
	text := m.Text()
	if text == u.text {
		return
	}
	u.text, u.items = text, m.Items
	u.menu.Send(sel("removeAllItems"))
	for i, it := range m.Items {
		if it.Separator {
			u.menu.Send(sel("addItem:"), class("NSMenuItem").Send(sel("separatorItem")))
			continue
		}
		var action objc.SEL
		if it.Action != "" {
			action = sel("clicked:")
		}
		mi := class("NSMenuItem").Send(sel("alloc")).Send(sel("initWithTitle:action:keyEquivalent:"), nsString(it.Label), action, nsString(""))
		if it.Status {
			title := statusTitle(it)
			mi.Send(sel("setAttributedTitle:"), title) // the item keeps its own copy
			title.Send(sel("release"))
		}
		if it.Action != "" {
			mi.Send(sel("setTarget:"), u.delegate)
			mi.Send(sel("setTag:"), i)
			mi.Send(sel("setEnabled:"), true)
		} else {
			mi.Send(sel("setEnabled:"), false)
		}
		if it.Checked {
			mi.Send(sel("setState:"), 1)
		}
		u.menu.Send(sel("addItem:"), mi)
		mi.Send(sel("release"))
	}
}

// statusColor is the dot's colour per state: system colours, which follow light and dark mode.
var statusColor = map[Level]string{
	Live: "systemGreenColor", Serving: "systemBlueColor", Paused: "systemGrayColor",
	Problem: "systemOrangeColor", Offline: "systemRedColor", NotConnected: "systemGrayColor",
}

// statusTitle is "● Live" with the dot coloured; the text keeps the menu's own colour.
func statusTitle(it Item) objc.ID {
	attrs := func(color objc.ID) objc.ID {
		return class("NSDictionary").Send(sel("dictionaryWithObject:forKey:"), color, nsString("NSColor"))
	}
	title := class("NSMutableAttributedString").Send(sel("new"))
	dot := class("NSAttributedString").Send(sel("alloc")).Send(sel("initWithString:attributes:"), nsString("● "),
		attrs(class("NSColor").Send(sel(statusColor[it.Level]))))
	text := class("NSAttributedString").Send(sel("alloc")).Send(sel("initWithString:attributes:"), nsString(it.Label),
		attrs(class("NSColor").Send(sel("labelColor"))))
	title.Send(sel("appendAttributedString:"), dot)
	title.Send(sel("appendAttributedString:"), text)
	dot.Send(sel("release"))
	text.Send(sel("release"))
	return title
}

func (u *darwinUI) click(i int) {
	if i < 0 || i >= len(u.items) {
		return
	}
	if quit := Do(u.items[i].Action); quit {
		u.app.Send(sel("terminate:"), objc.ID(0))
	}
	u.text = "" // redraw: a toggled check mark
	u.refresh()
}

// restart hands over to the updated binary in a new process and ends this one. On failure the icon
// goes on as it is and stops watching.
func (u *darwinUI) restart() {
	u.unlock()
	err := startFresh(u.watch.path)
	fmt.Fprintln(os.Stderr, "GarageAI icon: could not start the updated binary:", err)
	u.watch.fi = nil
	if unlock, err := lock(); err == nil {
		u.unlock = unlock
	} else {
		u.unlock = func() {}
	}
}

// startFresh starts the icon in a new process and returns only when that failed. A new process,
// not exec in this one: macOS ties the menu bar to the process, and after an exec the icon runs
// without being shown (garage-m5, 2026-12-29). The login item is restarted by launchd.
func startFresh(path string) error {
	if os.Getenv("XPC_SERVICE_NAME") == loginLabel {
		out, err := exec.Command("launchctl", "kickstart", "-k", fmt.Sprintf("gui/%d/%s", os.Getuid(), loginLabel)).CombinedOutput()
		if err != nil {
			return fmt.Errorf("launchctl kickstart: %v: %s", err, strings.TrimSpace(string(out)))
		}
		time.Sleep(10 * time.Second) // launchd ends this process
		return errors.New("launchd did not restart the icon")
	}
	c := exec.Command(path, "tray")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
