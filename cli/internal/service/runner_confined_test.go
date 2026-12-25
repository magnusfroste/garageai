package service

import (
	"runtime"
	"strings"
	"testing"
)

func TestRunnerDefinitionsKeepTheAccount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Runner has no account of its own on Windows yet")
	}
	args := RunnerArgs("a/b:Q4", 8090, 32768)
	want := RunnerSettings{Model: "a/b:Q4", Port: 8090, Context: 32768}
	groups := func(g string) bool { return g == "render" }
	for _, confined := range []bool{true, false} {
		for name, def := range map[string]string{
			"unit":  runnerUnit("/var/lib/x", "/usr/local/lib/garageai/runner", args, confined, groups),
			"plist": strings.NewReplacer("<string>", " ", "</string>", " ").Replace(runnerPlist("/x/home", "/x/runner", args, confined)),
		} {
			got, ok := ParseRunnerCmdline(def)
			got.Confined = definitionConfined(def)
			want.Confined = confined
			if !ok || got != want {
				t.Errorf("%s, confined %v: read back %+v, want %+v", name, confined, got, want)
			}
			if confined && !strings.Contains(def, "User="+RunnerAccount()+"\n") && !strings.Contains(def, "<key>UserName</key> "+RunnerAccount()+" ") {
				t.Errorf("%s does not name the account:\n%s", name, def)
			}
		}
	}
	if u := runnerUnit("/h", "/r", args, true, groups); !strings.Contains(u, "SupplementaryGroups=render\n") || !strings.Contains(u, "ReadWritePaths=/h\n") {
		t.Errorf("unit:\n%s", u)
	}
}
