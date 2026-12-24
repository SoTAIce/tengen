package agent

import (
	"strings"
	"testing"
)

func TestHandOverKeepsHowItBegan(t *testing.T) {
	first, long := "User: 做分账网页", "User: 改一下\n\nClaude: "+strings.Repeat("报", 3000)
	for name, c := range map[string]struct {
		before []string
		want   string
	}{
		"nothing": {nil, ""},
		"short":   {[]string{first, "b", "c"}, first + "\n\nb\n\nc"},
		"long":    {[]string{first, long, long, long, long, long, "z"}, first + "\n\n…\n\n" + strings.Join([]string{long, long, long, long}, "\n\n") + "\n\nz"},
	} {
		got := HandOver("接着做", c.before)
		if want := "接着做\n\n" + handOverZH + "\n\n" + c.want; got != want {
			t.Errorf("%s: %d characters", name, len([]rune(got)))
		}
		if WithoutNote(got) != "接着做" {
			t.Errorf("%s: the user would see more than their words", name)
		}
	}
	for _, before := range [][]string{{strings.Repeat("a", 20000) + "END"}, {first, strings.Repeat("a", 20000) + "END"}, {strings.Repeat("b", 9000), strings.Repeat("a", 20000) + "END"}} {
		got := HandOver("go on", before)
		if n := len([]rune(got)); n > maxHandOver+300 || !strings.HasSuffix(got, "aEND") {
			t.Error(n, got[len(got)-20:])
		}
		if len(before) > 1 && !strings.Contains(got, before[0][:20]) {
			t.Error("the beginning is gone")
		}
	}
}

func TestNotesAreHidden(t *testing.T) {
	for _, prompt := range []string{"do it", "做网页"} {
		for _, role := range []string{"", Lead, Helper} {
			o := Start{Agent: "claude", Prompt: prompt, Role: role, Subagents: true, Delegate: true, Past: "## 2026-01-02 x", Records: role == Lead}
			if s := withNotes(o); !strings.HasSuffix(s, o.Past) || WithoutNote(s) != prompt {
				t.Errorf("%q", WithoutNote(s))
			}
			if strings.Contains(withNotes(o), "with record") != (role == Lead && prompt == "do it") {
				t.Errorf("%s: %s", role, withNotes(o))
			}
		}
	}
	if WithoutNote("go on"+Renamed) != "go on" {
		t.Error(WithoutNote("go on" + Renamed))
	}
	for _, brief := range []string{"in blue", "用蓝色"} {
		if s := "go on" + NewBrief(brief, "- x"); WithoutNote(s) != "go on" || !strings.Contains(s, brief) {
			t.Error(s)
		}
	}
}
