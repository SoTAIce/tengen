package term

import (
	"strings"
	"testing"
)

func TestFindRewind(t *testing.T) {
	screen := `> /fork
  ⎿  Forked conversation.
────────
>
────────
Rewind Conversation (chat only)
Workspace and artifact files are left untouched.

  第一句 做甲
    (43m ago)

> 三三
    (40m ago)

  (current)

Keyboard: ↑/↓ Navigate  enter Select  esc Cancel
`
	m := findRewind(strings.Split(screen, "\n"))
	if !m.shown || m.item != "三三" {
		t.Errorf("%+v", m)
	}
	if m := findRewind(strings.Split(strings.ReplaceAll(screen, "Keyboard:", ""), "\n")); m.shown {
		t.Errorf("%+v", m)
	}
	for _, x := range []struct {
		item, message string
		want          bool
	}{
		{"第一行的话 第二行 <b> 很长很长...", "第一行的话\n第二行 <b> 很长很长很长", true},
		{"等等...", "等等...", true},
		{"three", "three four", false},
		{"three...", "threw", false},
		{"/compact 预算的结论", "预算的结论", true},
		{"/compact 预算的...", "/compact 预算的结论", true},
		{"", "", true},
		{"...", "x", false},
	} {
		if got := isShortFor(x.item, x.message); got != x.want {
			t.Errorf("%q for %q: %v", x.item, x.message, got)
		}
	}
}
