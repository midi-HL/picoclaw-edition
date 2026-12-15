package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
)

// TestMultiKeyRotation_EndToEnd_CandidatesFromConfig exercises the REAL
// config -> agent path: LoadConfig (which runs expandMultiKeyModels), then
// resolveAgentFallbacks + resolveModelCandidates.
//
// This is the gate the previous round was missing: fallback_rotation_test.go
// hand-builds candidates and never sees config parsing, so a field mismatch
// between expansion (ModelConfig.Fallbacks) and resolution
// (AgentDefaults.ModelFallbacks) went undetected.
func TestMultiKeyRotation_EndToEnd_CandidatesFromConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{
  "version": 3,
  "agents": { "defaults": { "model_name": "rotest", "provider": "openai" } },
  "model_list": [{
    "model_name": "rotest",
    "provider": "openai",
    "model": "sensenova-6.8-flash-lite",
    "api_base": "https://example.invalid/v1",
    "api_keys": ["k1", "k2", "k3"],
    "key_rotation": true,
    "enabled": true
  }]
}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	fallbacks := resolveAgentFallbacks(
		cfg, nil, &cfg.Agents.Defaults, cfg.Agents.Defaults.GetModelName(),
	)
	candidates := resolveModelCandidates(
		cfg,
		cfg.Agents.Defaults.Provider,
		cfg.Agents.Defaults.GetModelName(),
		fallbacks,
	)

	if len(candidates) != 3 {
		t.Fatalf("expected 3 candidates from 3 api_keys, got %d (fallbacks=%v); "+
			"with a single candidate rotateCandidates early-returns and key_rotation is a no-op",
			len(candidates), fallbacks)
	}

	cfg.Agents.Defaults.ImageModel = "rotest"
	cfg.Agents.Defaults.ImageModelFallbacks = []string{"openai/vision-backup"}
	image := resolveModelCandidates(cfg, "openai", "rotest", resolveImageFallbacks(cfg, &cfg.Agents.Defaults))
	if len(image) != 4 || image[3].Model != "vision-backup" || image[3].Rotate {
		t.Fatalf("expected three vision keys followed by a fixed fallback, got %v", image)
	}
	for i, c := range candidates {
		if !image[i].Rotate || image[i].StableKey() != c.StableKey() {
			t.Fatalf("unexpected image key slot %d", i)
		}
	}

	// Every candidate must carry the rotation flag so the chain actually rotates.
	for _, c := range candidates {
		if !c.Rotate {
			t.Fatalf("candidate %s/%s missing Rotate flag", c.Provider, c.Model)
		}
	}
}

// key_rotation and provider_rotation must be independently controllable:
// a virtual __key_N entry only represents an extra key, so enabling only
// provider_rotation must not rotate keys, and vice versa.
func TestRotation_FlagsAreIndependent(t *testing.T) {
	dir := t.TempDir()

	load := func(t *testing.T, jsonBody string) *config.Config {
		t.Helper()
		p := filepath.Join(dir, "c.json")
		if err := os.WriteFile(p, []byte(jsonBody), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.LoadConfig(p)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	const base = `{"version":3,
 "agents":{"defaults":{"model_name":"m","provider":"openai"}},
 "model_list":[{"model_name":"m","provider":"openai","model":"x",
   "api_base":"https://e.invalid/v1","api_keys":["k1","k2"],
   %s "enabled":true}]}`

	// Only provider_rotation: the extra key must NOT rotate.
	cfg := load(t, strings.Replace(base, "%s", `"provider_rotation":true,`, 1))
	fb := resolveAgentFallbacks(cfg, nil, &cfg.Agents.Defaults, "m")
	cands := resolveModelCandidates(cfg, "openai", "m", fb)
	for _, c := range cands {
		if c.Rotate {
			t.Fatalf("provider_rotation alone must not rotate keys; candidate %s has Rotate", c.Model)
		}
	}

	// Only key_rotation: every candidate (primary + virtual keys) rotates.
	cfg = load(t, strings.Replace(base, "%s", `"key_rotation":true,`, 1))
	fb = resolveAgentFallbacks(cfg, nil, &cfg.Agents.Defaults, "m")
	cands = resolveModelCandidates(cfg, "openai", "m", fb)
	if len(cands) < 2 {
		t.Fatalf("expected >=2 candidates, got %d", len(cands))
	}
	for _, c := range cands {
		if !c.Rotate {
			t.Fatalf("key_rotation must set Rotate on %s", c.Model)
		}
	}
}

// Several non-virtual entries may share a model_name (load balancing). The
// fallback lookup must scan all of them, not stop at the first one.
func TestMultiKeyRotation_FindsFallbacksAmongDuplicateNames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dup.json")
	raw := `{
  "version": 3,
  "agents": { "defaults": { "model_name": "dup", "provider": "openai" } },
  "model_list": [
    { "model_name": "dup", "provider": "openai", "model": "x",
      "api_base": "https://a.invalid/v1", "api_keys": ["k1"], "enabled": true },
    { "model_name": "dup", "provider": "openai", "model": "x",
      "api_base": "https://b.invalid/v1", "api_keys": ["k2", "k3"],
      "key_rotation": true, "enabled": true }
  ]
}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}

	fb := resolveAgentFallbacks(cfg, nil, &cfg.Agents.Defaults, "dup")
	if len(fb) == 0 {
		t.Fatal("expected fallbacks from the duplicate-name entry that has multiple keys")
	}
}

// An unresolved "<model>__key_N" entry must be skipped, not sent to the
// provider as a raw model id (which yields "Invalid model: ...__key_1").
func TestResolveModelCandidates_SkipsUnresolvedKeyEntries(t *testing.T) {
	cfg := &config.Config{}
	cfg.ModelList = []*config.ModelConfig{{
		ModelName: "m", Provider: "openai", Model: "real-model",
		APIBase: "https://e.invalid/v1", Enabled: true,
	}}

	cands := resolveModelCandidates(cfg, "openai", "m", []string{"m__key_1", "m__key_2"})

	if len(cands) != 1 {
		t.Fatalf("expected only the primary candidate, got %d: %+v", len(cands), cands)
	}
	if cands[0].Model != "real-model" {
		t.Fatalf("unexpected model %q", cands[0].Model)
	}
}
