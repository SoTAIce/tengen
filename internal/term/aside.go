package term

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	xansi "github.com/charmbracelet/x/ansi"

	"tengen/internal/status"
)

// ErrNoAside is returned if a program does not show what /btw gives.
var ErrNoAside = errors.New("this version of the agent does not answer beside its work, update it")

const (
	asideLines = 500              // what the screen gets for a long answer
	asideShown = 15 * time.Second // until something of it has to show
)

// aside is what a program shows of a question beside the work.
type aside struct {
	open bool // it can be closed with Escape
	done bool
	cut  bool // the screen is too low for all of it
	text string
}

// Aside asks a question with /btw, which Claude Code and Antigravity answer
// beside their work, and takes the answer from the screen: they write it down
// nowhere. Messages wait until it is there. Ending ctx gives up.
func (s *Session) Aside(ctx context.Context, question string) (string, error) {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	question = strings.Join(strings.Fields(sanitize(question)), " ")
	if question == "" {
		return "", errors.New("empty message")
	}
	if s.asks() {
		return "", ErrAsks
	}
	s.closeAside() // one that somebody has opened in the terminal
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	s.endAside = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.endAside = nil
		s.mu.Unlock()
	}()
	if err := s.write([]byte("/btw " + question)); err != nil {
		return "", err
	}
	time.Sleep(200*time.Millisecond + min(time.Duration(len(question))*time.Millisecond/4, time.Second))
	if s.asks() { // the text stays in the message line, and Enter would say yes
		return "", ErrAsks
	}
	if err := s.enter(); err != nil {
		return "", err
	}
	defer s.closeAside()
	seen, begun := false, time.Now()
	for {
		a, err := s.readAside()
		if err != nil {
			return "", err
		}
		seen = seen || a.open
		switch {
		case a.done:
			return s.wholeAside(a), nil
		case seen && !a.open:
			return "", errors.New("the answer was closed")
		case !seen && time.Since(begun) > asideShown:
			return "", ErrNoAside
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// readAside fails when the program asks for something else by now.
func (s *Session) readAside() (aside, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exited {
		return aside{}, errors.New("the program has exited")
	}
	if s.statusLocked().State == status.Blocked {
		return aside{}, ErrAsks
	}
	if s.screen == nil {
		return aside{}, ErrNoAside
	}
	return findAside(s.screen.lines(), int(s.cols)), nil
}

// wholeAside makes the screen higher for a moment if not all of it fits.
func (s *Session) wholeAside(a aside) string {
	if !a.cut {
		return a.text
	}
	s.mu.Lock()
	cols, rows := s.cols, s.rows
	s.mu.Unlock()
	s.resize(cols, asideLines)
	defer func() {
		s.closeAside()
		s.mu.Lock()
		still := s.cols == cols && s.rows == asideLines // nobody else has changed it
		s.mu.Unlock()
		if still {
			s.resize(cols, rows)
		}
	}()
	best, expanded := a, false
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		time.Sleep(200 * time.Millisecond)
		now, err := s.readAside()
		if err != nil || !now.done {
			break
		}
		if len(now.text) > len(best.text) {
			best = now
		}
		if !now.cut {
			best = now
			break
		}
		if !expanded && time.Until(end) < 2500*time.Millisecond {
			if expanded = true; s.canExpand() {
				s.write([]byte("\t"))
			}
		}
	}
	if best.cut {
		best.text += "\n\n…"
	}
	return best.text
}

func (s *Session) canExpand() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.screen != nil && slices.ContainsFunc(s.screen.lines(), func(l string) bool { return strings.Contains(l, "Tab to expand") })
}

// closeAside presses Escape only while the answer is there: without it, that
// would stop the work.
func (s *Session) closeAside() {
	for range 3 {
		if a, err := s.readAside(); err != nil || !a.open {
			return
		}
		if s.write([]byte("\x1b")) != nil {
			return
		}
		for range 10 {
			time.Sleep(100 * time.Millisecond)
			if a, err := s.readAside(); err != nil || !a.open {
				time.Sleep(100 * time.Millisecond) // or it would belong to the next key
				return
			}
		}
	}
}

var (
	asideRule = regexp.MustCompile(`^\s*▔{10,}`)
	asideMore = regexp.MustCompile(`\s+[↑↓█░▲▼│┃]\s*$`)
	indented  = regexp.MustCompile(`^( *)`)
)

func findAside(lines []string, width int) aside {
	for i, l := range lines {
		lines[i] = strings.TrimRight(xansi.Strip(l), " \r")
	}
	if a := claudeAside(lines, width); a.open {
		return a
	}
	return agyAside(lines, width)
}

// Claude Code puts it below a rule, with earlier questions above:
//
//	▔▔▔▔
//	  /btw question
//
//	    answer
//
//	  c to copy · f to fork · esc to close
func claudeAside(lines []string, width int) (a aside) {
	from, to := -1, -1
	for i, l := range lines {
		if asideRule.MatchString(l) {
			from, to = i, -1
		} else if from >= 0 && strings.Contains(l, "esc to close") {
			to = i
		}
	}
	if to < 0 || slices.ContainsFunc(lines[to+1:], func(l string) bool { return l != "" }) {
		return
	}
	in, asked := lines[from+1:to], -1
	for i, l := range in {
		if strings.HasPrefix(l, "  /btw") {
			asked = i
		}
	}
	if asked < 0 {
		return
	}
	a.open, a.done = true, strings.Contains(lines[to], "to copy")
	for asked < len(in) && in[asked] != "" {
		asked++
	}
	body := slices.Clone(in[asked:])
	for i, l := range body {
		if loc := asideMore.FindStringIndex(l); loc != nil && xansi.StringWidth(l) >= width-4 {
			a.cut = a.cut || strings.ContainsAny(l[loc[0]:], "↓▼")
			body[i] = strings.TrimRight(l[:loc[0]], " ")
		}
	}
	a.text = unwrap(body, 4, width, false)
	return
}

// Antigravity puts it in a box with a line on the left, above the message line.
func agyAside(lines []string, width int) (a aside) {
	last := -1
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "┃") {
			last = i
		}
	}
	if last < 0 {
		return
	}
	first := last
	for first > 0 && strings.HasPrefix(strings.TrimSpace(lines[first-1]), "┃") {
		first--
	}
	var in []string
	for _, l := range lines[first : last+1] {
		_, rest, _ := strings.Cut(l, "┃")
		in = append(in, strings.TrimPrefix(rest, " "))
	}
	foot := in[len(in)-1]
	if a.open = strings.Contains(foot, "Esc to"); !strings.HasPrefix(in[0], "/btw") {
		a.open = a.open && first == 0 // it is higher than the screen
		return
	}
	a.done = a.open && strings.Contains(foot, "to dismiss")
	a.cut = strings.Contains(foot, "truncated") || strings.Contains(foot, "Tab to expand")
	body := in[1 : len(in)-1]
	for len(body) > 0 && body[0] != "" { // the rest of a long question
		body = body[1:]
	}
	a.text = unwrap(body, 2, width-6, true)
	return
}

// unwrap takes away the indentation, and puts lines together again that were
// only broken because the screen ends there. With whole, Chinese text is kept
// together until the next space as if it were one word.
func unwrap(lines []string, indent, width int, whole bool) string {
	var out []string
	wide := 0 // how far the latest line of the screen reached
	for _, l := range lines {
		n := min(indent, len(indented.FindString(l)))
		l = l[n:]
		words := strings.TrimLeft(l, " ")
		first, _, _ := strings.Cut(words, " ")
		if r := []rune(first); !whole && len(r) > 0 && xansi.StringWidth(string(r[0])) > 1 {
			first = string(r[0]) // may be broken after every character
		}
		k := len(out) - 1
		if words != "" && k >= 0 && out[k] != "" && !special(words) && !strings.HasPrefix(strings.TrimSpace(out[k]), "|") &&
			wide+1+xansi.StringWidth(first) > width-indent-4 {
			glue := " "
			if before := []rune(out[k]); wide >= width-indent-6 && (xansi.StringWidth(string(before[len(before)-1])) > 1 || xansi.StringWidth(string([]rune(first)[:1])) > 1) {
				glue = ""
			}
			out[k] += glue + words
		} else {
			out = append(out, l)
		}
		wide = xansi.StringWidth(l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

var specialLine = regexp.MustCompile(`^([-*•+] |\d+[.)] |#+ |[|│┌├└>])`)

// special lines begin something of their own.
func special(s string) bool { return specialLine.MatchString(s) }
