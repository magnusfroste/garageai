package runnerfit

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Runner's roster of the model files it validates (docs/model-tiers.json), with the backends each
// one passed on. Since 1.7.0 Tier 1 holds only the files above Runner's download bar and Tier 2
// carries the same kind of recorded pass, so both count. tiers.json is a compact snapshot taken at
// the pinned Version: regenerate it whenever Version moves (`python3 gen-tiers.py vX.Y.Z >
// tiers.json`; the PR that bumps Runner shows both), so Door recommends what that exact release
// was validated with, and never fetches a list at run time.
//
//go:embed tiers.json
var tiersJSON []byte

type tierRow struct {
	ID           string   `json:"id"`
	Model        string   `json:"model"`
	Quantization string   `json:"quantization"`
	Features     []string `json:"features"`
	Repo         string   `json:"repo"`
	File         string   `json:"file"`
	Bytes        int64    `json:"bytes"`
	Licence      string   `json:"licence"`
	// FailsFidelity: Runner's own claim for the row says the file fails its fidelity bar against
	// the parent model ("fails the fidelity bar", "runs below the fidelity bar", "8x the bar",
	// "outside the 0.05 bar": the wordings gen-tiers.py knows); it runs, but should not be sold.
	FailsFidelity bool                `json:"fails_fidelity"`
	Pass          map[string]tierPass `json:"pass"` // backend (cpu, cuda, metal) -> its passing gate
}

type tierPass struct {
	Date          string `json:"date"`
	DeviceClass   string `json:"device_class"`
	RunnerVersion string `json:"runner_version"`
}

var tierRows = func() []tierRow {
	var t struct {
		Rows []tierRow `json:"rows"`
	}
	if err := json.Unmarshal(tiersJSON, &t); err != nil {
		panic("runnerfit: tiers.json: " + err.Error())
	}
	return t.Rows
}()

// chatModel: a plain text model a buyer can chat with. Not a decision head, an MTP draft head, a
// LoRA adapter, or an experimental surgery of a model.
func (r tierRow) chatModel() bool {
	text := false
	for _, f := range r.Features {
		switch {
		case f == "text":
			text = true
		case f == "decisions", f == "mtp", f == "adapters":
			return false
		}
	}
	return text && !strings.Contains(r.ID, "surgical") && !strings.Contains(r.ID, "removed")
}

// restrictedLicences limit who may use the model commercially; a garage sells its answers, so
// Door does not recommend them (the operator can still choose one).
var restrictedLicences = map[string]bool{
	"lfm1.0":       true, // LFM Open License v1.0: commercial use only under US$10M annual revenue
	"cc-by-nc-4.0": true, // Creative Commons non-commercial (Hemmingway 1 and 1.5, Runner 1.15.0)
}

// sellable: fit to be recommended to a garage that sells answers.
func (r tierRow) sellable() bool { return !r.FailsFidelity && !restrictedLicences[r.Licence] }

func (r tierRow) tools() bool {
	for _, f := range r.Features {
		if strings.HasPrefix(f, "tools") {
			return true
		}
	}
	return false
}

// hf is the -hf spec: the repository and the file's whole stem as the tag. Runner matches a tag as
// a whole token of the file's stem (src/hfhub.c, tag_matches), so the full stem picks exactly this
// file even in a repository with a ladder of quants.
func (r tierRow) hf() string {
	return r.Repo + ":" + strings.TrimSuffix(r.File, ".gguf")
}

// fetchable: -hf can name the file. A tag is matched against a .gguf file's stem; a file in a
// subdirectory or with another ending (unsloth's Mainline_Support/*.gguf_file, Runner 1.22.0)
// cannot be picked that way, so Door does not recommend it.
func (r tierRow) fetchable() bool {
	return strings.HasSuffix(r.File, ".gguf") && !strings.Contains(r.File, "/")
}

// minGB: the smallest file recommended. Runner validates tiny models too (SmolLM2-135M, 1.18.0);
// they run, but are no product for a buyer, so a machine that only fits one gets the fallback.
const minGB = 0.8

// shortQuant names a quantization in a few words. Runner describes some files at length (how a
// selective mix was made, 1.24.0); the operator sees the first clause, or the file's stem.
func (r tierRow) shortQuant() string {
	q := r.Quantization
	if len(q) <= 60 {
		return q
	}
	return strings.TrimSuffix(r.File[strings.LastIndex(r.File, "/")+1:], ".gguf")
}

// needsOptIn: Runner uses this backend for the model only with an environment variable that Door's
// service does not set, and runs it on the processor otherwise. Inkling 2 Mini on CUDA needs
// RUNNER_INKLING2_CUDA=1 (MANUAL, 1.25.0 to 1.27.0; Metal is automatic since 1.27.0).
func (r tierRow) needsOptIn(backend string) bool {
	return backend == "cuda" && strings.HasPrefix(r.ID, "inkling-2-")
}

// cpuMaxGB: the largest file recommended on the CPU. Decode there is bounded by memory bandwidth
// over the file size: a 7 GB file reads at most about 5 tokens/s on a laptop's dual-channel RAM, a
// 5.3 GB one about 7, so Granite 4.2 8B is preferred over Gemma 4 12B (Runner 1.15.0 passes both).
const cpuMaxGB = 6

// validatedModel picks the best Tier 1 model for a backend ("CUDA", "Metal", "CPU") within budgetGB
// of memory for the model: one that passed on that backend, with room for its KV cache, preferring
// models that call tools (agents) and then the largest. On the CPU it stays at cpuMaxGB or less,
// where decode is still usable. ok is false when none fits; the caller falls back to its own table.
func validatedModel(backend string, budgetGB float64) (Model, bool) {
	key := strings.ToLower(backend)
	var fit []tierRow
	for _, r := range tierRows {
		if _, ok := r.Pass[key]; !ok || !r.chatModel() || !r.sellable() || !r.fetchable() || r.needsOptIn(key) {
			continue
		}
		gb := float64(r.Bytes) / 1e9
		if gb < minGB || gb*1.2+1 > budgetGB || (key == "cpu" && gb > cpuMaxGB) {
			continue
		}
		fit = append(fit, r)
	}
	if len(fit) == 0 {
		return Model{}, false
	}
	sort.SliceStable(fit, func(i, j int) bool {
		if fit[i].tools() != fit[j].tools() {
			return fit[i].tools()
		}
		return fit[i].Bytes > fit[j].Bytes
	})
	r := fit[0]
	p := r.Pass[key]
	why := fmt.Sprintf("validated by Runner on %s (%s) on %s with Runner %s", p.DeviceClass, backend, p.Date, p.RunnerVersion)
	if r.tools() {
		why += "; it calls tools, which agents need"
	}
	return Model{HF: r.hf(), Name: fmt.Sprintf("%s (%s)", r.Model, r.shortQuant()), SizeGB: roundGB(float64(r.Bytes) / 1e9), Why: why, Tools: r.tools()}, true
}

func roundGB(v float64) float64 { return float64(int(v*10+0.5)) / 10 }
