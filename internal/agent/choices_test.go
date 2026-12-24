package agent

import (
	"strings"
	"testing"
)

func TestChoices(t *testing.T) {
	claude := claudeModels([]byte(`{"response":{"response":{"models":[{"value":"default","resolvedModel":"claude-opus-5-6","description":"Use the default model (currently Opus 5.6) · $4/$20 per Mtok"},{"value":"opus","resolvedModel":"claude-opus-5-6","description":"Opus 5.6 · For complex work · $4/$20 per Mtok"},{"value":"fable","resolvedModel":"claude-fable-5-2","description":"Fable 5.2 · For your toughest challenges · $8/$40 per Mtok"},{"value":"sonnet","resolvedModel":"claude-sonnet-5-6","description":"Sonnet 5.6 · Most efficient for simpler tasks · $2/$10 per Mtok"},{"value":"haiku","resolvedModel":"claude-haiku-5-5","description":"Haiku 5.5 · Fastest for quick answers · $0.10/$0.50 per Mtok ($0.50/$2.50 for prompts over 100k)"}]}}}` + "\n"))
	older := claudeModels([]byte(`{"response":{"response":{"models":[{"value":"default","resolvedModel":"claude-opus-5-5","description":"Use the default model (currently Opus 5.5) · $4/$20 per Mtok"},{"value":"haiku","resolvedModel":"claude-haiku-5-5","description":"Haiku 5.5 · Fastest · $1/$5 per Mtok"}]}}}` + "\n"))
	codex := codexModels([]byte(`{"models":[{"slug":"big","display_name":"Big","description":"Our most capable model.","visibility":"list"},{"slug":"small","display_name":"Small","description":"Fast and affordable model for easier tasks.","visibility":"list"},{"slug":"old","display_name":"Old","description":"Legacy model for coding.","visibility":"list"},{"slug":"before","display_name":"Before","description":"Previous generation model.","visibility":"list"},{"slug":"mute","display_name":"Mute","visibility":"list"}]}`))
	agy := antigravityModels([]byte("neon-high\tNeon (High)\nneon-medium\tNeon (Medium)\nneon-low\tNeon (Low)\nhelium-low\tHelium (Low)\nplain\tPlain\n"))
	for name, c := range map[string]struct {
		id, usual string
		models    []Model
		want      string
	}{
		"nothing dearer than the default": {"claude", "claude-opus-5-6", claude, "claude-opus-5-6 claude-sonnet-5-6 claude-haiku-5-5"},
		"with more room":                  {"claude", "claude-opus-5-6[1m]", claude, "claude-opus-5-6 claude-sonnet-5-6 claude-haiku-5-5"},
		"a cheaper default":               {"claude", "claude-sonnet-5-6", claude, "claude-sonnet-5-6 claude-haiku-5-5"},
		"the cheapest already":            {"claude", "claude-haiku-5-5", claude, ""},
		"a default that is not listed":    {"claude", "claude-opus-5-5", older, "claude-opus-5-5 claude-haiku-5-5"},
		"an unknown default":              {"claude", "mine", claude, ""},
		"no default":                      {"codex", "", codex, ""},
		"no old ones, none unexplained":   {"codex", "big", codex, "big small"},
		"less thinking of the same":       {"antigravity", "neon-high", agy, "neon-high neon-medium neon-low"},
		"not of another":                  {"antigravity", "neon-low", agy, ""},
		"no levels":                       {"antigravity", "plain", agy, ""},
	} {
		r := &Registry{models: map[string][]Model{c.id: c.models}, defaults: map[string]string{c.id: c.usual}}
		var got []string
		for _, m := range r.Choices(c.id) {
			got = append(got, m.ID)
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: %q, want %q", name, s, c.want)
		}
	}
	r := &Registry{models: map[string][]Model{"claude": claude}, defaults: map[string]string{"claude": "claude-opus-5-6"}}
	if s := Describe(r.Choices("claude")); !strings.HasPrefix(s, "claude-opus-5-6 (the default): For complex work · $4/$20 per Mtok; claude-sonnet-5-6: Most efficient") {
		t.Error(s)
	}
}
