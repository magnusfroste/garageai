package main

import "testing"

func TestParseUninstall(t *testing.T) {
	for _, c := range []struct {
		args []string
		want uninstallOptions
		ok   bool
	}{
		{nil, uninstallOptions{}, true},
		{[]string{"-y"}, uninstallOptions{yes: true}, true},
		{[]string{"--yes", "--purge"}, uninstallOptions{yes: true, purge: true}, true},
		{[]string{"--keep-runner"}, uninstallOptions{keepRunner: true}, true},
		{[]string{"--keep-runner", "--purge"}, uninstallOptions{keepRunner: true, purge: true}, false},
		{[]string{"--prune"}, uninstallOptions{}, false}, // a typo must not uninstall
	} {
		if got, ok := parseUninstall(c.args); got != c.want || ok != c.ok {
			t.Errorf("%v: %+v %v", c.args, got, ok)
		}
	}
}

func TestStartProgress(t *testing.T) {
	const gb = 1 << 30
	if s := startProgress(37*gb, 37*gb); s != "loading the model" {
		t.Error(s)
	}
	if s := startProgress(37*gb, 39*gb); s != "2.0 GB downloaded" {
		t.Error(s)
	}
}
