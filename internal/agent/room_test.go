package agent

import (
	"strings"
	"testing"
	"time"

	"narwhal/internal/store"
)

func TestRoom(t *testing.T) {
	now := time.Now()
	soon, past := now.Add(3*time.Hour), now.Add(-time.Minute)
	for name, c := range map[string]struct {
		windows []Window
		model   string
		want    float64
		known   bool
	}{
		"the tightest counts":   {[]Window{{Used: 10, Resets: soon}, {Used: 80, Resets: soon}}, "", 80, true},
		"a limit that is over":  {[]Window{{Used: 100, Resets: past}, {Used: 5, Resets: soon}}, "", 5, true},
		"for another model":     {[]Window{{Used: 10}, {Name: "Opus", Used: 100}}, "claude-sonnet-1", 10, true},
		"for this model":        {[]Window{{Used: 10}, {Name: "Opus", Used: 100}}, "claude-opus-1", 100, true},
		"another one is left":   {[]Window{{Name: "Neon", Used: 100}, {Name: "Helium", Used: 30}}, "", 30, true},
		"only others are known": {[]Window{{Name: "Neon", Used: 100}}, "helium", 0, false},
		"nothing is known":      {nil, "", 0, false},
	} {
		if got, ok := roomIn(c.windows, c.model, now); got.Used != c.want || ok != c.known {
			t.Errorf("%s: %+v %v", name, got, ok)
		}
	}
	if s := (Room{92, soon}).String(); s != "92% used, resets in 3 hours" {
		t.Error(s)
	}
}

func TestLeadKnowsUsageAndParts(t *testing.T) {
	o := Start{Agent: "claude", Prompt: "@Codex 写后端", Role: Lead, Team: []store.Member{{Agent: "codex", As: "Codex"}, {Agent: "antigravity"}}, Usage: "codex 92% used"}
	note := roleNote(o)
	if !strings.Contains(note, "codex 92% used") || !strings.Contains(note, "@Codex 是 codex") {
		t.Error(note)
	}
	if got := WithoutNote(o.Prompt + note); got != o.Prompt {
		t.Errorf("the user sees %q", got)
	}
	o.Team[0].Model = "gpt-x"
	if note = roleNote(o); !strings.Contains(note, "@Codex 是 codex，型号 gpt-x") {
		t.Error(note)
	}
	o.Prompt, o.Usage, o.Team[0].As = "Write it", "", ""
	if note = roleNote(o); strings.Contains(note, "@") || strings.Contains(note, "used") {
		t.Error(note)
	}
}
