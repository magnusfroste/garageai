package tunnel

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestReportsTravelBetweenTheHalves(t *testing.T) {
	saved := global
	defer func() { global = saved; reportTo = nil; inFlight.Store(0) }()
	global = &stats{}

	var pipe bytes.Buffer // the network half
	ReportTo(&pipe)
	countInFlight(1)
	now := time.Now().UTC()
	keepSample(Sample{At: now, Path: "chat", Status: 200, TotalMs: 1500, Model: "muse", OutTokens: 12})
	if len(global.samples) != 0 {
		t.Fatal("the network half kept the sample itself")
	}

	reportTo = nil // the root half
	inFlight.Store(0)
	ready := false
	seen := int64(-1)
	r := &spy{r: strings.NewReader(pipe.String()), at: func() { seen = InFlight() }}
	ReadReports(r, func() { ready = true })
	if !ready || seen != 1 {
		t.Errorf("ready %v, in flight %d; want true, 1", ready, seen)
	}
	if InFlight() != 0 {
		t.Errorf("in flight %d after the network half ended, want 0", InFlight())
	}
	if s := global.samples; len(s) != 1 || s[0].Model != "muse" || s[0].OutTokens != 12 || !s[0].At.Equal(now) {
		t.Errorf("samples: %+v", s)
	}
}

// spy calls at when the reader is at its end: everything before it has been handled.
type spy struct {
	r  *strings.Reader
	at func()
}

func (s *spy) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil {
		s.at()
	}
	return n, err
}

func TestReadReportsTrustsNothing(t *testing.T) {
	saved := global
	defer func() { global = saved; inFlight.Store(0) }()
	global = &stats{}
	line := `{"sample":{"at":"9999-01-01T00:00:00Z","path":"../../etc","out_tokens":-5,"model":"` + strings.Repeat("x", 5000) + `"}}`
	ReadReports(strings.NewReader("not json\n"+`{"in_flight":-7}`+"\n"+line+"\n"+strings.Repeat("y", 1<<20)), nil)
	if len(global.samples) != 1 {
		t.Fatalf("%d samples, want 1", len(global.samples))
	}
	s := global.samples[0]
	if time.Since(s.At) > time.Minute || s.Path != "other" || s.OutTokens != 0 || len(s.Model) != 200 {
		t.Errorf("not made sane: at %v path %q out %d model %d chars", s.At, s.Path, s.OutTokens, len(s.Model))
	}
	if _, err := json.Marshal(global.samples); err != nil {
		t.Error(err)
	}
}
