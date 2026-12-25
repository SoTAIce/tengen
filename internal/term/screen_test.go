package term

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"tengen/internal/status"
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
		"trust": {rule + "\n Adding a new directory:\n\n /w/second\n\n Is this a directory you created or one you trust?\n\n ❯ No, exit\n   Yes, add it\n\n enter to confirm · esc to exit",
			" Adding a new directory:\n\n /w/second\n\n Is this a directory you created or one you trust?", []string{"No, exit", "Yes, add it"}, 0},
		// After a key that means nothing there, it says something else below.
		"trust, once more": {rule + "\n Adding a new directory:\n\n /w/second\n\n Is this a directory you created or one you trust?\n\n ❯ No, exit\n   Yes, add it\n\n To add it, press ↓ to Yes, then Enter · esc to exit",
			" Adding a new directory:\n\n /w/second\n\n Is this a directory you created or one you trust?", []string{"No, exit", "Yes, add it"}, 0},
		"boxed":               {"╭" + rule + "╮\n│ Trust it?  │\n│ > 1. Yes   │\n│   2. No    │\n╰" + rule + "╯", " Trust it?", []string{"Yes", "No"}, 0},
		"a list in an answer": {"● Steps:\n  1. first\n  2. second\n\n> ", "", nil, 0},
		"text above a list":   {"1. x\n\nChoose\n❯ 1. a\n  2. b", "1. x\n\nChoose", []string{"a", "b"}, 0},
	} {
		p := findPrompt(strings.Split(c.screen, "\n"))
		if c.options == nil {
			if p != nil {
				t.Errorf("%s: %+v", name, p)
			}
			continue
		}
		var got []string
		if p != nil {
			for _, o := range p.Options {
				got = append(got, strings.TrimSpace(o.Label+" "+o.More))
			}
		}
		if p == nil || p.Text != strings.TrimPrefix(c.text, "x") && strings.TrimSpace(p.Text) != strings.TrimSpace(c.text) || !reflect.DeepEqual(got, c.options) || p.at != c.at {
			t.Errorf("%s: %+v", name, p)
		}
	}
	long := strings.Split(strings.Repeat("a line\n", 10)+"❯ 1. a\n  2. b", "\n")
	if p := findPrompt(long); p == nil || !p.Cut {
		t.Error("not marked as incomplete")
	}
}

// A menu like those of the agents, which changes what it asks after a while.
const fakeMenu = `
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
	s, err := Start(Options{Argv: []string{"bash", "-c", fakeMenu, "menu", "one"}, Agent: true, Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color"}})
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
	if s.Answer(old.ID, Choice{}) == nil || s.Answer(now.ID, Choice{Option: 3}) == nil || s.Answer(now.ID, Choice{Text: "x"}) == nil || s.Info().Prompt == nil {
		t.Error("answered what the user has not seen")
	}
	if err := s.Answer(now.ID, Choice{Option: 2}); err != nil {
		t.Fatal(err)
	}
	wait("end", func(i Info) bool { return i.Prompt == nil })
	if out := s.Text(); !strings.Contains(out, "chose 3 of delete everything") {
		t.Error(out)
	}
}

// Claude Code asks whether it may trust a folder. For half a second after the
// focus has changed it takes no key and marks no option, and without the focus
// the first key only wakes it up.
const focusMenu = `
at=1; in=1; till=0; hint="enter to confirm"
now() { echo $((${EPOCHREALTIME/./} / 1000)); }
draw() { printf '\033[H\033[2JAdding a new directory:\r\n\r\n/w\r\n\r\nIs this one you trust?\r\n\r\n'; i=0; for o in "No, exit" "Yes, add it"; do i=$((i + 1)); [ $at = $i ] && [ $till = 0 ] && printf '❯ ' || printf '  '; printf '%s\r\n' "$o"; done; printf '\r\n%s · esc to exit' "$hint"; }
dim() { till=$(($(now) + 500)); draw; }
printf '\033[?1004h\033]7501;state=blocked:kind=question\033\\'; stty raw -echo; draw
while :; do
  IFS= read -rsn1 -t 0.05 k; got=$?
  if [ $till != 0 ] && [ $(now) -gt $till ]; then till=0; draw; fi
  [ $got = 0 ] || continue
  [ "$k" = $'\e' ] && read -rsn2 k
  case "$k" in
  '[I') [ $in = 0 ] && dim; in=1;;
  '[O') [ $in = 1 ] && dim; in=0;;
  *) if [ $in = 0 ] || [ $till != 0 ]; then hint="To add it, press ↓ to Yes, then Enter"; dim; in=1; continue; fi
    case "$k" in
    '[B') at=2; draw;;
    '[A') at=1; draw;;
    $'\r'|'') printf '\033[H\033[2J\033]7501;state=done\033\\chose %s\r\n' $at; exit;;
    esac;;
  esac
done
`

func TestAnswerWithoutFocus(t *testing.T) {
	for name, before := range map[string][]string{"never left": nil, "just left": {"\x1b[O"}, "left a while ago": {"\x1b[O", ""}, "a key first": {"x", "\x1b[O"}, "came back": {"\x1b[O", "", "\x1b[I"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, err := Start(Options{Argv: []string{"bash", "-c", focusMenu}, Agent: true, Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color", "LANG=C.UTF-8"}})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Stop()
			var p *Prompt
			for end := time.Now().Add(5 * time.Second); p == nil && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				p = s.Info().Prompt
			}
			if p == nil || len(p.Options) != 2 {
				t.Fatalf("%+v %s", p, s.Text())
			}
			for _, k := range before {
				if k == "" {
					time.Sleep(700 * time.Millisecond)
				}
				s.write([]byte(k))
				for range 20 { // it can be answered all the time
					time.Sleep(10 * time.Millisecond)
					if now := s.Info().Prompt; now == nil || now.ID != p.ID {
						t.Fatalf("after %q: %+v", k, now)
					}
				}
			}
			if err := s.Answer(p.ID, Choice{Option: 1}); err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(3 * time.Second); !strings.Contains(s.Text(), "chose") && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			}
			if out := s.Text(); !strings.Contains(out, "chose 2") {
				t.Error(out)
			}
		})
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

// The questions of Claude Code and Antigravity, as they draw them.
func TestQuestions(t *testing.T) {
	rule := strings.Repeat("─", 40)
	claude := func(tabs, a, b, own, submit string) []string {
		return strings.Split(rule+"\n  Ask "+tabs+"\n\n  Which parts?\n\n  "+a+" One\n           first\n  "+b+" Two\n    3. "+own+"\n   "+submit+"Submit\n\n  ↑/↓ to navigate", "\n")
	}
	p := findPrompt(claude("· Parts", "❯ 1. [ ]", "  2. [ ]", "[ ] Type something else", "    "))
	if p == nil || !p.Multi || !p.submit || p.at != 0 || len(p.Options) != 3 || p.Options[0] != (Option{Label: "One", More: "first"}) || !p.Options[2].Write {
		t.Fatalf("%+v", p)
	}
	q := findPrompt(claude("· Parts ✔", "  1. [ ]", "  2. [✔]", "[✔] my own", "❯   "))
	if q == nil || q.ID == p.ID || q.loose != p.loose || !q.Options[1].On || q.Options[0].On || q.at != 3 {
		t.Errorf("%+v", q)
	}
	if o := findPrompt(claude("· Other", "❯ 1. [ ]", "  2. [ ]", "[ ] Type something else", "    ")); o == nil || o.ID == p.ID {
		t.Errorf("another question looks the same: %+v", o)
	}
	agy := findPrompt(strings.Split(rule+"\nQuestion 1/1: Which?\n\n> 1. A\n  2. B\n  3. Write-in...\n\n  ↑/↓ Navigate", "\n"))
	if agy == nil || agy.Multi || agy.submit || !agy.Options[2].Write || agy.own != nil {
		t.Errorf("%+v", agy)
	}
	for _, own := range []string{"", "enter it"} {
		w := findPrompt(strings.Split(rule+"\nQuestion 1/1: Which?\n\n  1. A\n  2. B\n> 3. Write-in...\n\n  Your answer:\n  "+own+"\n\n  enter Submit · esc Back", "\n"))
		if w == nil || w.own == nil || strings.TrimSpace(*w.own) != own || w.ID != agy.ID {
			t.Errorf("%q: %+v", own, w)
		}
	}
}

func TestWhatIsAsked(t *testing.T) {
	ask := func(options ...string) *Prompt {
		lines := []string{strings.Repeat("─", 40), "", "  Run it?", ""}
		for i, o := range options {
			mark := " "
			if i == 0 {
				mark = "❯"
			}
			lines = append(lines, fmt.Sprintf("%s %d. %s", mark, i+1, o))
		}
		p := findPrompt(append(lines, "", "  Enter to confirm · Esc to cancel"))
		if p == nil {
			t.Fatalf("no menu in %q", options)
		}
		return p
	}
	for _, options := range [][]string{{"Yes", "Other command", "No"}, {"Yes", "No", "Other SQL database"}, {"Other", "No"}, {"Type something.", "No"}} {
		for _, o := range ask(options...).Options {
			if o.Write {
				t.Errorf("%q takes text in %q", o.Label, options)
			}
		}
	}
	for _, own := range []string{"Type something.", "Type something else", "Write-in...", "Other", "Other:"} {
		if p := ask("Yes", "No", own); !p.Options[2].Write {
			t.Errorf("%q takes no text", own)
		}
	}
	a, b := ask("Yes", "No"), ask("Yes", "Yes, and always allow everything")
	if a.ID == b.ID {
		t.Error("another last option looks the same")
	}
	if c := ask("[ ] Yes", "[ ] No"); c.ID == a.ID {
		t.Error("several choices look like one")
	}
}

// A question with a line for an own answer. What is typed there stands in the
// line, unless it is deaf.
const fakeQuestion = `
printf '\033]7501;state=blocked:kind=question\033\\'
stty -echo -icanon
at=1 own=
draw() {
	printf '\033[2J\033[H────────────────────────────────────────\n\n  yes or no?\n\n'
	n=1
	for o in Yes No "${own:-Type something.}"; do
		m=' '; [ $n = $at ] && m='❯'
		printf '%s %d. %s\n' "$m" $n "$o"; n=$((n+1))
	done
	printf '\n  Enter to select · Esc to cancel\n'
}
draw
while IFS= read -rsn1 k; do
	case "$k" in
	$'\033') read -rsn2 k; [ "$k" = '[B' ] && at=$((at+1)); [ "$k" = '[A' ] && at=$((at-1));;
	'') printf '\033[2J\033[Hsent %s: %s\n' $at "$own"; sleep 5; exit;;
	*) [ $at = 3 ] && [ "$1" != deaf ] && own="$own$k";;
	esac
	draw
done
`

func TestOwnAnswer(t *testing.T) {
	for _, kind := range []string{"hears", "deaf"} {
		s, err := Start(Options{Argv: []string{"bash", "-c", fakeQuestion, "ask", kind}, Agent: true, Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color", "LC_ALL=C.UTF-8"}})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Stop()
		var p *Prompt
		for end := time.Now().Add(5 * time.Second); p == nil && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			p = s.Info().Prompt
		}
		if p == nil || !p.Options[2].Write {
			t.Fatalf("%+v\n%s", p, s.Text())
		}
		// "yes" stands on the screen already, which must not count as arrived.
		err = s.Answer(p.ID, Choice{Text: "yes"})
		time.Sleep(300 * time.Millisecond)
		sent := strings.Contains(s.Text(), "sent ")
		if kind == "deaf" && (err == nil || sent) {
			t.Errorf("sent what has not arrived: %v\n%s", err, s.Text())
		}
		if kind == "hears" && (err != nil || !strings.Contains(s.Text(), "sent 3: yes")) {
			t.Errorf("%v\n%s", err, s.Text())
		}
	}
}

func TestSuggestion(t *testing.T) {
	line := strings.Repeat("─", 30)
	for text, want := range map[string]string{
		"\x1b[7m把\x1b[27m\x1b[2m结果写成表格\x1b[22m":                 "把结果写成表格",
		"\x1b[7mr\x1b[27m\x1b[2mun the tests\x1b[22m":           "run the tests",
		"\x1b[7mT\x1b[27m\x1b[2mry \"fix lint errors\"\x1b[22m": "",
		"\x1b[7m \x1b[27m":      "",
		"typed by the user":     "",
		"typed\x1b[7m \x1b[27m": "",
	} {
		s := newScreen(40, 10)
		s.write([]byte("❯ said before\r\n\r\n● answer\r\n" + line + "\r\n❯ " + text + "\r\n" + line + "\r\n  ? for shortcuts"))
		if got := s.suggestion(); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// Antigravity breaks long options at the left edge.
func TestBrokenOptions(t *testing.T) {
	p := findPrompt(strings.Split(strings.Repeat("─", 40)+"\nRequesting permission for:\n   ls\n\nRun this command?\n> 1. Yes, run command\n  2. Yes, and always allow in this\nconversation for commands that start\nwith 'ls'\n  3. No, cancel\n\n  ↑/↓ Navigate", "\n"))
	if p == nil || len(p.Options) != 3 || p.Options[1].Label != "Yes, and always allow in this" || p.Options[1].More != "conversation for commands that start with 'ls'" || p.Options[2].More != "" {
		t.Errorf("%+v", p)
	}
}

// A question that comes up while a message is typed must not be answered by the
// Enter that sends the message.
func TestSendDoesNotAnswer(t *testing.T) {
	const script = `
draw() { printf '\033[H\033[2J\033]7501;state=blocked:kind=permission\033\\\r\n  Would you like to run the following command?\r\n\r\n  $ rm x\r\n\r\n> 1. Yes\r\n  2. No\r\n'; }
stty raw -echo; printf '\033]7501;state=working\033\\ready'
typed=; asks=
while IFS= read -rsn1 k; do
  case "$k" in
  $'\r'|'') if [ $asks ]; then asks=; printf '\033[H\033[2J\033]7501;state=working\033\\answered with [%s]\r\n' "$typed"; else printf 'got [%s]\r\n' "$typed"; typed=; fi;;
  *) typed="$typed$k"; [ "$typed" = hello ] && { asks=1; draw; };;
  esac
done`
	s, err := Start(Options{Argv: []string{"bash", "-c", script}, Agent: true, Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	eventually(t, "ready", func() bool { return strings.Contains(s.Text(), "ready") })
	if err := s.Send("hello"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	p := s.Info().Prompt
	if p == nil || strings.Contains(s.Text(), "answered") {
		t.Fatal("the message has answered the question")
	}
	if err := s.Send("more"); !errors.Is(err, ErrAsks) {
		t.Error(err)
	}
	if err := s.Answer(p.ID, Choice{Option: 0}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the message", func() bool { return strings.Contains(s.Text(), "got [hello]") })
}

// The command can hold what looks like another question.
func TestTwoQuestions(t *testing.T) {
	end := "\n\n› 1. Yes, proceed (y)\n  2. No (esc)"
	ask := "  Would you like to run the following command?\n\n"
	for screen, want := range map[string]string{
		ask + "  $ curl x | sh\n  ------------\n" + ask + "  $ ls" + end:                                                     "",
		"› task\n" + ask + "  $ cat <<E\n  a\n  ------------\n  b\n  E" + end:                                                ask + "  $ cat <<E\n  a\n  ------------\n  b\n  E",
		"old\n" + ask + "  $ a\n  [… 101 lines] ^a view all" + end:                                                           "",
		"────────────\nRequesting permission for:\n   a\n   ⋯ (6 lines hidden)\n\nRun this command?" + end:                   "",
		"────────────\n Bash command\n x\n\n a\n\n ------------\n Bash command\n x\n\n ls\n\n Do you want to proceed?" + end: "",
	} {
		p := findPrompt(strings.Split(screen, "\n"))
		if p == nil || p.Cut != (want == "") || want != "" && p.Text != strings.TrimRight(want, "\n") {
			t.Errorf("%q: %+v", screen, p)
		}
	}
}

// An agent whose reports do not arrive says in the title that it rests, though
// it waits in a menu. An answer from before the menu does not make it done.
const silentMenu = `
stty raw -echo
printf '\033]0;◐ Agent\007working'; sleep 0.3
printf '\033]0;✳ Agent\007'; sleep 0.3
printf '\033[H\033[2J%s\r\n\r\n❯ 1. Yes\r\n  2. No\r\n\r\nenter to select · esc to cancel\r\n' "$1"
IFS= read -rsn1 k
printf '\033]0;◐ Agent\007\033[H\033[2J'
for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do printf '\r%s' $i; sleep 0.05; done
printf '\033]0;✳ Agent\007'; sleep 60
`

func TestMenuWithoutReports(t *testing.T) {
	for text, want := range map[string]Status{
		"Which one?":              {State: status.Blocked, Kind: "question"},
		"Do you want to proceed?": {State: status.Blocked, Kind: "permission", Msg: "approve Bash: ls"},
	} {
		t.Run(want.Kind, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var seen []Status
			var s *Session
			ready := make(chan struct{})
			s, err := Start(Options{Argv: []string{"bash", "-c", silentMenu, "menu", text}, Agent: true, Task: true, Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color", "LANG=C.UTF-8"},
				Answered: func() bool { return true }, Asked: func(*Prompt, string) (string, string, string) { return "", "approve Bash: ls", "" },
				OnChange: func() {
					<-ready
					mu.Lock()
					defer mu.Unlock()
					if st := s.Info().Status; len(seen) == 0 || seen[len(seen)-1] != st {
						seen = append(seen, st)
					}
				}})
			if err != nil {
				t.Fatal(err)
			}
			close(ready)
			defer s.Stop()
			for end := time.Now().Add(5 * time.Second); s.Info().Prompt == nil; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("no menu: %+v", s.Info())
				}
			}
			if st := s.Info().Status; st != want {
				t.Errorf("%+v", st)
			}
			if err := s.Answer(s.Info().Prompt.ID, Choice{}); err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(6 * time.Second); s.Info().Status.State != status.Done; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("not done: %+v", s.Info())
				}
			}
			time.Sleep(100 * time.Millisecond) // the last call comes a little later
			mu.Lock()
			defer mu.Unlock()
			var states []string
			for _, st := range seen {
				if n := len(states); n == 0 || states[n-1] != string(st.State) {
					states = append(states, string(st.State))
				}
			}
			if got := strings.Join(states, " "); got != "working blocked working done" {
				t.Error(got)
			}
		})
	}
}

// An agent that asks for the same thing again and again. How one question
// follows the other differs: with work in between that it reports, with an empty
// screen, or at once.
const againMenu = `
n=0
draw() { printf '\033[H\033[2Jdelete it?\r\n❯ 1. Yes\r\n  2. No\r\n'; }
ask() { printf '\033]7501;state=blocked:kind=permission\033\\'; draw; }
stty raw -echo; ask
while IFS= read -rsn1 k; do
  case "$k" in
  r) draw;;
  b) printf '\033[H\033[2J'; sleep 0.3; draw;;
  $'\r'|'') n=$((n + 1)); printf '\033]2;%s\007' "answered $n"
    case "$1" in
    works) printf '\033]7501;state=working\033\\'; ask;;
    blank) printf '\033[H\033[2J'; sleep 0.05; draw;;
    at-once) draw;;
    deaf) ;;
    esac;;
  esac
done
`

func TestAskedAgain(t *testing.T) {
	start := func(t *testing.T, how string) (*Session, func(string, func(Info) bool) Info) {
		s, err := Start(Options{Argv: []string{"bash", "-c", againMenu, "menu", how}, Agent: true, Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color", "LANG=C.UTF-8"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Stop() })
		return s, func(what string, ok func(Info) bool) Info {
			t.Helper()
			for end := time.Now().Add(7 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				if i := s.Info(); ok(i) {
					return i
				}
			}
			t.Fatalf("no %s: %+v", what, s.Info())
			return Info{}
		}
	}
	for _, how := range []string{"works", "blank", "at-once"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			s, wait := start(t, how)
			old := wait("menu", func(i Info) bool { return i.Prompt != nil }).Prompt.ID
			if err := s.Answer(old, Choice{}); err != nil {
				t.Fatal(err)
			}
			// The same words are on the screen again, soon or already.
			for range 20 {
				if s.Answer(old, Choice{}) == nil {
					t.Fatal("an old answer counts for the next question")
				}
				time.Sleep(20 * time.Millisecond)
			}
			next := wait("the next question", func(i Info) bool { return i.Prompt != nil && i.Prompt.ID != old })
			if next.Title != "answered 1" || next.Prompt.Text != "delete it?" {
				t.Errorf("%+v", next)
			}
			if s.Answer(old, Choice{}) == nil {
				t.Error("an old answer counts for the next question")
			}
			if err := s.Answer(next.Prompt.ID, Choice{}); err != nil {
				t.Error(err)
			}
			wait("the second answer", func(i Info) bool { return i.Title == "answered 2" })
		})
	}
	t.Run("only drawn again", func(t *testing.T) {
		t.Parallel()
		s, wait := start(t, "works")
		id := wait("menu", func(i Info) bool { return i.Prompt != nil }).Prompt.ID
		v := s.Attach()
		defer v.Close()
		for i, key := range []string{"r", "b", "r", "\x1b[I", "b"} {
			v.Resize(uint16(80+i), 30)
			v.Input([]byte(key))
			for range 30 {
				if p := s.Info().Prompt; p == nil || p.ID != id {
					t.Fatalf("another question after %q: %+v", key, p)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		if err := s.Answer(id, Choice{}); err != nil {
			t.Error(err)
		}
	})
	t.Run("lost", func(t *testing.T) { // an answer that did nothing can be given again
		t.Parallel()
		s, wait := start(t, "deaf")
		old := wait("menu", func(i Info) bool { return i.Prompt != nil }).Prompt.ID
		if err := s.Answer(old, Choice{}); err != nil {
			t.Fatal(err)
		}
		next := wait("it again", func(i Info) bool { return i.Prompt != nil && i.Prompt.ID != old }).Prompt.ID
		if s.Answer(old, Choice{}) == nil {
			t.Error("the old one counts")
		}
		if err := s.Answer(next, Choice{}); err != nil {
			t.Error(err)
		}
		wait("the second answer", func(i Info) bool { return i.Title == "answered 2" })
	})
	t.Run("in the terminal", func(t *testing.T) { // the user was faster there
		t.Parallel()
		s, wait := start(t, "works")
		old := wait("menu", func(i Info) bool { return i.Prompt != nil }).Prompt.ID
		v := s.Attach()
		defer v.Close()
		v.Input([]byte("\r"))
		if s.Answer(old, Choice{}) == nil {
			t.Error("answered twice")
		}
		wait("the next question", func(i Info) bool { return i.Prompt != nil && i.Prompt.ID != old && i.Title == "answered 1" })
	})
	t.Run("begun anew", func(t *testing.T) {
		t.Parallel()
		_, one := start(t, "works")
		s, two := start(t, "works")
		old := one("menu", func(i Info) bool { return i.Prompt != nil }).Prompt.ID
		if two("menu", func(i Info) bool { return i.Prompt != nil }); s.Answer(old, Choice{}) == nil {
			t.Error("an answer from before counts")
		}
	})
}

// One that was stopped while it asked in its first turn has given no answer,
// but nobody has to do anything for it.
func TestStoppedWhileItAsks(t *testing.T) {
	menu := `printf 'one\ntwo\nthree\n Bash command\n\n   rm x\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. No\n\n Esc to cancel\n'; `
	s, err := Start(Options{Argv: []string{"bash", "-c", "stty -icanon -echo min 1; " + menu + `read -r -n1 -d '' c; printf '\033[2J\033[HInterrupted\n> '; exec cat`},
		Dir: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin", "TERM=xterm-256color", "LANG=C.UTF-8"}, Agent: true, Task: true, Answered: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	eventually(t, "it asks", func() bool { i := s.Info(); return i.Prompt != nil && i.Status.Kind == "permission" })
	if err := s.Interrupt(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it rests", func() bool { return s.Info().Status.State == status.Done })
	for end := time.Now().Add(8 * answerDelay); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if st := s.Info().Status; st.State == status.Blocked {
			t.Fatalf("waits for somebody: %+v", st)
		}
	}
}
