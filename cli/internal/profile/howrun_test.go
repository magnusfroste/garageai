package profile

import "testing"

func TestLaunchedAs(t *testing.T) {
	for _, c := range []struct {
		uid              int
		service, session bool
	}{{0, true, false}, {450, true, false}, {499, true, false}, {501, false, true}, {502, false, true}, {-1, false, false}} {
		if s, u := launchedAs(c.uid); s != c.service || u != c.session {
			t.Errorf("uid %d: service %v, login session %v", c.uid, s, u)
		}
	}
}
