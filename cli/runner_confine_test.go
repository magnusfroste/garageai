package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestRunnerSpeedUsesRunnersOwnClock(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"m.gguf"}]}`)
		case "/health": // 32 tokens a call: the first took 8 s (compiling), the second 2 s
			fmt.Fprintf(w, `{"tokens_generated":%d,"generate_seconds":%v}`, 100+32*calls, []float64{5, 13, 15}[calls])
		case "/v1/chat/completions":
			calls++
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	if got := runnerSpeed(port); got != 16 {
		t.Errorf("speed %v, want 16", got)
	}
	srv.Close()
	if got := runnerSpeed(port); got != 0 {
		t.Errorf("speed %v with nothing there, want 0", got)
	}
}
