package tunnel

import (
	"bufio"
	"encoding/json"
	"io"
	"sync"
	"time"
)

// On macOS and Linux the tunnel is two processes (tunnel_split_unix.go): the network half, which
// has no rights on the machine, serves the requests; the root half keeps the timings and the energy
// meter. An Event is what the first tells the second, one JSON object per line.
type Event struct {
	Ready    bool    `json:"ready,omitempty"` // the network half runs
	InFlight *int64  `json:"in_flight,omitempty"`
	Sample   *Sample `json:"sample,omitempty"`
}

var (
	reportMu sync.Mutex
	reportTo *json.Encoder // nil: this process keeps its own timings
)

// ReportTo sends this process's events to w instead of keeping them (the network half).
func ReportTo(w io.Writer) {
	reportMu.Lock()
	defer reportMu.Unlock()
	reportTo = json.NewEncoder(w)
	_ = reportTo.Encode(Event{Ready: true})
}

// countInFlight changes the count and reports it. Under one lock, so that the last number the
// other half hears is the right one.
func countInFlight(d int64) {
	reportMu.Lock()
	defer reportMu.Unlock()
	n := inFlight.Add(d)
	if reportTo != nil {
		_ = reportTo.Encode(Event{InFlight: &n})
	}
}

func keepSample(sm Sample) {
	reportMu.Lock()
	defer reportMu.Unlock()
	if reportTo != nil {
		_ = reportTo.Encode(Event{Sample: &sm})
		return
	}
	global.record(sm)
}

// ReadReports keeps what the network half reports until r ends (the root half). ready is called
// when it says it runs. The other side may be in a stranger's hands, so nothing here is trusted: a
// line has a size, and a sample is made to look like one of ours.
func ReadReports(r io.Reader, ready func()) {
	defer inFlight.Store(0)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 16<<10)
	for sc.Scan() {
		var e Event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Ready && ready != nil {
			ready()
		}
		if e.InFlight != nil && *e.InFlight >= 0 {
			inFlight.Store(*e.InFlight)
		}
		if e.Sample != nil {
			global.record(saneSample(*e.Sample, time.Now()))
		}
	}
	_, _ = io.Copy(io.Discard, r) // a line too long: go on emptying the pipe, or the other half stops
}

func saneSample(s Sample, now time.Time) Sample {
	if s.At.After(now) || s.At.Before(now.Add(-keepSamples)) {
		s.At = now
	}
	switch s.Path {
	case "chat", "completions", "embeddings", "models":
	default:
		s.Path = "other"
	}
	if len(s.Model) > 200 {
		s.Model = s.Model[:200]
	}
	for _, n := range []*int{&s.Status, &s.TTFBms, &s.TotalMs, &s.InTokens, &s.OutTokens} {
		if *n < 0 || *n > 1<<30 {
			*n = 0
		}
	}
	return s
}
