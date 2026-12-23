package term

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFindPrompt(t *testing.T) {
	rule := strings.Repeat("─", 40)
	for name, c := range map[string]struct {
		screen  string
		text    string
		options []string
		at      int
	}{
		"claude": {"● Working\n" + rule + "\n Bash command\n   rm x\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. Yes, and don’t ask again for\n      rm *\n   3. No\n\n Esc to cancel",
			" Bash command\n   rm x\n\n Do you want to proceed?", []string{"Yes", "Yes, and don’t ask again for rm *", "No"}, 0},
		"codex": {"› the task\n\n  Would you like to run the following command?\n\n  $ rm x\n\n  1. Yes, proceed (y)\n› 2. No (esc)\n\n  Press enter to confirm",
			"  Would you like to run the following command?\n\n  $ rm x", []string{"Yes, proceed (y)", "No (esc)"}, 1},
		"boxed":               {"╭" + rule + "╮\n│ Trust it?  │\n│ > 1. Yes   │\n│   2. No    │\n╰" + rule + "╯", " Trust it?", []string{"Yes", "No"}, 0},
		"a list in an answer": {"● Steps:\n  1. first\n  2. second\n\n> ", "", nil, 0},
		"several choices":     {"Which?\n❯ 1. [ ] a\n  2. [x] b", "", nil, 0},
		"text above a list":   {"1. x\n\nChoose\n❯ 1. a\n  2. b", "1. x\n\nChoose", []string{"a", "b"}, 0},
	} {
		p := findPrompt(strings.Split(c.screen, "\n"))
		if c.options == nil {
			if p != nil {
				t.Errorf("%s: %+v", name, p)
			}
			continue
		}
		if p == nil || p.Text != strings.TrimPrefix(c.text, "x") && strings.TrimSpace(p.Text) != strings.TrimSpace(c.text) || !reflect.DeepEqual(p.Options, c.options) || p.at != c.at {
			t.Errorf("%s: %+v", name, p)
		}
	}
	long := strings.Split(strings.Repeat("a line\n", 10)+"❯ 1. a\n  2. b", "\n")
	if p := findPrompt(long); p == nil || !p.Cut {
		t.Error("not marked as incomplete")
	}
}

// A menu like those of the agents, which changes what it asks after a while.
const menu = `
printf '\033]7501;state=blocked:kind=permission\033\\'
at=1; ask="delete $1"
draw() { printf '\033[H\033[2J%s?\r\n' "$ask"; for i in 1 2 3; do [ $at = $i ] && printf '> ' || printf '  '; printf '%s. option %s\r\n' $i $i; done; }
draw
stty raw -echo
while IFS= read -rsn1 k; do
  case "$k" in
  $'\e') read -rsn2 k; [ "$k" = '[B' ] && at=$((at + 1)); [ "$k" = '[A' ] && at=$((at - 1)); printf '\033[2J'; sleep 0.1; draw;;
  $'\r'|'') printf '\033[H\033[2J\033]7501;state=done\033\\chose %s of %s\r\n' $at "$ask"; exit;;
  n) ask="delete everything"; draw;;
  esac
done
`

func TestAnswer(t *testing.T) {
	s, err := Start(Options{Argv: []string{"bash", "-c", menu, "menu", "one"}, Agent: true, Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	wait := func(what string, ok func(Info) bool) Info {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if i := s.Info(); ok(i) {
				return i
			}
		}
		t.Fatalf("no %s: %+v", what, s.Info())
		return Info{}
	}
	old := wait("menu", func(i Info) bool { return i.Prompt != nil }).Prompt
	if old.Text != "delete one?" || len(old.Options) != 3 {
		t.Errorf("%+v", old)
	}
	s.write([]byte("n")) // it asks something else before the user has decided
	now := wait("other menu", func(i Info) bool { return i.Prompt != nil && i.Prompt.ID != old.ID }).Prompt
	v := s.Attach() // a small window opens and shows it as well
	v.Resize(40, 5)
	time.Sleep(2 * lookAfter)
	if p := s.Info().Prompt; p == nil || p.ID != now.ID || !p.Cut {
		t.Errorf("after a resize: %+v", p)
	}
	v.Close()
	if s.Answer(old.ID, 0) == nil || s.Answer(now.ID, 3) == nil || s.Info().Prompt == nil {
		t.Error("answered what the user has not seen")
	}
	if err := s.Answer(now.ID, 2); err != nil {
		t.Fatal(err)
	}
	wait("end", func(i Info) bool { return i.Prompt == nil })
	if out := s.Text(); !strings.Contains(out, "chose 3 of delete everything") {
		t.Error(out)
	}
}

func TestTitlesDoNotShow(t *testing.T) {
	s := newScreen(40, 6)
	defer s.close()
	all := "one\r\n\x1b]0;✳ Claude\x07two\x1b]2;⚑ ✦ x\x1b\\\r\n\x1b[1mthree\x1b[m\x1bPq✳\x1b\\!"
	for i := range len(all) { // in pieces of any size
		s.write([]byte{all[i]})
	}
	if got := strings.TrimRight(strings.Join(s.lines(), "|"), "| "); got != "one|two|three!" {
		t.Errorf("%q", got)
	}
}
