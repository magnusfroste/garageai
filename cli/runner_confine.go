package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/magnusfroste/garageai/cli/internal/service"
)

// Runner used to run as root. A garage set up before that changed is moved to the account without
// rights (service/runner.go) by the heartbeat, once, when it is quiet: same release, model, port and
// window. Without its rights Runner might not reach the GPU, and then it serves from the processor
// and still answers, many times slower. So its speed is measured before and after, and Runner goes
// back to root when it does not come up or got slower; doctor and the portal then say so. A failed
// move is tried again by the next Door version, not every five minutes.

const confinedSpeedFloor = 0.6 // of the speed before: well under the spread between two runs

func maybeConfineRunner() {
	s, ok := service.RunnerConfig()
	if !ok || s.Confined || !service.CanConfine() {
		return
	}
	st := service.LoadUpdateState()
	if st.ConfineTried == version || !runnerQuiet(s.Port) {
		return
	}
	before := runnerSpeed(s.Port)
	if before == 0 {
		return // not up yet, or fetching its model: later
	}
	fmt.Printf("%s moving Runner from root to the account %s\n", service.Now(), service.RunnerAccount())
	after, err := confineRunner(s, before)
	st = service.LoadUpdateState()
	st.ConfineTried, st.ConfineError = version, ""
	if err != nil {
		st.ConfineError = err.Error()
		fmt.Printf("%s Runner runs as root again: %v\n", service.Now(), err)
	} else {
		fmt.Printf("%s Runner runs as %s: %.1f tokens/s (%.1f before)\n", service.Now(), service.RunnerAccount(), after, before)
	}
	service.SaveUpdateState(st)
}

func confineRunner(s service.RunnerSettings, before float64) (after float64, err error) {
	bin, root := service.RunnerPath(), s
	s.Confined = true
	service.RemoveRunner()
	if err = service.InstallRunner(bin, s); err == nil {
		if !waitRunner(s.Port, runnerStartLimit) {
			err = fmt.Errorf("it did not answer on 127.0.0.1:%d within %s", s.Port, runnerStartLimit)
		} else if after = runnerSpeed(s.Port); after < before*confinedSpeedFloor {
			err = fmt.Errorf("%.1f tokens/s as %s, %.1f as root", after, service.RunnerAccount(), before)
		}
	}
	if err == nil {
		return after, nil
	}
	service.RemoveRunner()
	if e := service.InstallRunner(bin, root); e != nil {
		return 0, fmt.Errorf("%w; and starting it as root again failed: %v", err, e)
	}
	return 0, err
}

// runnerSpeed is Runner's tokens per second on a short answer, by its own clock (/health counts
// tokens and seconds): the better of two runs, since the first may include compiling GPU code. 0
// when it does not answer.
func runnerSpeed(port int) float64 {
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	cl := &http.Client{Timeout: 2 * time.Minute}
	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if !getJSON(cl, base+"/v1/models", &models) || len(models.Data) == 0 {
		return 0
	}
	type clock struct {
		Tokens  float64 `json:"tokens_generated"`
		Seconds float64 `json:"generate_seconds"`
	}
	body, _ := json.Marshal(map[string]any{"model": models.Data[0].ID, "max_tokens": 32,
		"messages": []map[string]string{{"role": "user", "content": "Count from 1 to 40, separated by commas."}}})
	best := 0.0
	for i := 0; i < 2; i++ {
		var a, b clock
		if !getJSON(cl, base+"/health", &a) {
			return best
		}
		resp, err := cl.Post(base+"/v1/chat/completions", "application/json", bytes.NewReader(body))
		if err != nil {
			return best
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !getJSON(cl, base+"/health", &b) {
			return best
		}
		if n, sec := b.Tokens-a.Tokens, b.Seconds-a.Seconds; n > 0 && sec > 0 && n/sec > best {
			best = n / sec
		}
	}
	return best
}

func getJSON(cl *http.Client, url string, v any) bool {
	resp, err := cl.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(v) == nil
}
