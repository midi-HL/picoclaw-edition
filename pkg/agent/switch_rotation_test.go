package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
)

func TestSwitchModelRefreshesMultiKeyFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		override []string
	}{
		{"model fallbacks", nil},
		{"explicit override", []string{"backup"}},
		{"explicit empty override", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			const raw = `{"version":3,"agents":{"defaults":{"provider":"openai","model_name":"first"}},
"model_list":[
    {"model_name":"first","model":"openai/first","api_keys":["a1","a2"],"key_rotation":true},
    {"model_name":"second","model":"openai/second","api_keys":["b1","b2","b3"],"key_rotation":true},
    {"model_name":"backup","model":"openai/backup","api_keys":["c1"]}
]}`
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			cfg.Agents.Defaults.Workspace = dir
			if tc.override != nil {
				cfg.Agents.List = []config.AgentConfig{{ID: "custom", Default: true, Workspace: dir,
					Model: &config.AgentModelConfig{Primary: "first", Fallbacks: tc.override}}}
			}
			al := NewAgentLoop(cfg, bus.NewMessageBus(), nil)
			defer al.Close()
			agent := al.GetRegistry().GetDefaultAgent()
			runtime := al.buildCommandsRuntime(context.Background(), agent, nil)
			for _, target := range []string{"second", "backup", "first"} {
				if _, err := runtime.SwitchModel(target); err != nil {
					t.Fatal(err)
				}
				want := tc.override
				if want == nil {
					mc, err := cfg.GetModelConfig(target)
					if err != nil {
						t.Fatal(err)
					}
					want = mc.Fallbacks
				}
				if !slices.Equal(agent.Fallbacks, want) {
					t.Fatalf("switched to %s with fallback list %v, want %v", target, agent.Fallbacks, want)
				}
				expected := []string{target}
				for _, name := range want {
					if name != target {
						expected = append(expected, name)
					}
				}
				var got []string
				for i, c := range agent.Candidates {
					got = append(got, c.DisplayName)
					if i != 0 && agent.CandidateProviders[candidateProviderKey(c)] == nil {
						t.Fatalf("missing provider for %s", c.DisplayName)
					}
				}
				if !slices.Equal(got, expected) {
					t.Fatalf("candidate names %v, want %v", got, expected)
				}
			}
		})
	}
}
