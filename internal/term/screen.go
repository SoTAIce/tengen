package term

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/vt"
)

// screen follows what a program shows, so that the menus with which agents ask
// for permission can be shown and answered outside of the terminal.
type screen struct {
	e *vt.Emulator
	// clipped is true after the screen became narrower, until the program has
	// drawn it again: ends of lines are missing.
	clipped bool
	in      byte // what the last byte belonged to, see visible
}

func newScreen(cols, rows uint16) *screen {
	s := &screen{e: vt.NewEmulator(int(cols), int(rows))}
	go io.Copy(io.Discard, s.e) // its answers to queries; the real terminal gives those
	return s
}

// A sequence the emulator cannot take must not end the daemon. The menu is then
// answered in the terminal, as it always can be.
func (s *screen) write(p []byte) {
	defer s.giveUp()
	if s.e != nil {
		s.e.Write(s.visible(p))
		s.clipped = false
	}
}

// visible leaves out titles and other strings for the terminal itself. They
// show nothing, and the emulator ends them at a byte that is also a part of
// characters such as ✳ and ✦, which agents like to put there.
func (s *screen) visible(p []byte) []byte {
	const text, escape, hidden, hiddenEscape = 0, 1, 2, 3
	out := make([]byte, 0, len(p)+1)
	for _, b := range p {
		switch s.in {
		case text:
			if b == 0x1b {
				s.in = escape
				continue
			}
			out = append(out, b)
		case escape:
			switch b {
			case ']', 'P', '_', '^', 'X':
				s.in = hidden
			case 0x1b:
				out = append(out, 0x1b)
			default:
				s.in = text
				out = append(out, 0x1b, b)
			}
		case hidden:
			switch b {
			case 0x07, 0x18, 0x1a:
				s.in = text
			case 0x1b:
				s.in = hiddenEscape
			}
		case hiddenEscape:
			switch b {
			case '\\':
				s.in = text
			case 0x1b:
			default: // something new began without an end of the string
				s.in = text
				out = append(out, 0x1b, b)
			}
		}
	}
	return out
}

func (s *screen) resize(cols, rows uint16) {
	defer s.giveUp()
	if s.e == nil {
		return
	}
	// Terminals keep the line with the cursor when they shrink, by moving
	// everything up. The emulator would cut off what is below.
	at, height := s.e.CursorPosition(), s.e.Height()
	if up := at.Y - int(rows) + 1; up > 0 {
		fmt.Fprintf(s.e, "\x1b[%d;1H%s\x1b[%d;%dH", height, strings.Repeat("\n", up), at.Y-up+1, at.X+1)
	}
	s.clipped = s.clipped || int(cols) < s.e.Width()
	s.e.Resize(int(cols), int(rows))
}

func (s *screen) giveUp() {
	if recover() != nil {
		s.e = nil
	}
}

func (s *screen) close() {
	if s.e != nil {
		s.e.Close()
	}
}

// prompt returns the menu on the screen, if there is one.
func (s *screen) prompt() *Prompt {
	p := findPrompt(s.lines())
	if p != nil && s.clipped {
		p.Cut = true
	}
	return p
}

func (s *screen) lines() (out []string) {
	defer s.giveUp()
	if s.e == nil {
		return nil
	}
	return strings.Split(s.e.String(), "\n")
}

// Prompt is a menu in which an agent waits for a choice.
type Prompt struct {
	ID      string   `json:"id"` // changes with everything that is shown
	Text    string   `json:"text"`
	Cut     bool     `json:"cut,omitempty"` // it began above the top of the screen
	Options []string `json:"options"`
	at      int      // the option that is marked now
}

var (
	optionLine = regexp.MustCompile(`^[\s│┃|]*([❯›>▶→•●]\s*)?([1-9])[.)]\s+(\S.*?)[\s│┃|]*$`)
	ruleLine   = regexp.MustCompile(`^[\s│┃]*[─━═╌╍┄┅▔▁╭╮╰╯┌┐└┘-]{8,}[\s│┃]*$`)
	checkbox   = regexp.MustCompile(`^(\[[ xX✓✔]?\]|[☐☑☒◯◉○◻◼])`)
	edges      = regexp.MustCompile(`^\s*[│┃]\s?|\s*[│┃]\s*$`)
)

// maxPromptLines is how much is shown of what a menu is about.
const maxPromptLines = 40

// findPrompt looks for the last menu on the screen: options numbered from 1, of
// which one is marked. Menus with several choices at once are not for buttons.
func findPrompt(lines []string) *Prompt {
	for end := len(lines) - 1; end >= 0; end-- {
		if m := optionLine.FindStringSubmatch(lines[end]); m == nil || m[2] == "1" {
			continue
		}
		if p := menuEndingAt(lines, end); p != nil {
			return p
		}
	}
	return nil
}

func menuEndingAt(lines []string, end int) *Prompt {
	last, _ := strconv.Atoi(optionLine.FindStringSubmatch(lines[end])[2])
	p := &Prompt{Options: make([]string, last), at: -1}
	first, want := -1, last
	below := 0 // lines of text since the option under it
	for i := end; i >= 0 && want > 0; i-- {
		m := optionLine.FindStringSubmatch(lines[i])
		if m == nil {
			if ruleLine.MatchString(lines[i]) {
				return nil
			}
			if below++; below > 6 {
				return nil
			}
			continue
		}
		if n, _ := strconv.Atoi(m[2]); n != want {
			return nil
		}
		if checkbox.MatchString(m[3]) {
			return nil
		}
		text := m[3]
		// A long option goes on in the next lines, further in than its number. A
		// description looks the same, and helps as well.
		for _, l := range lines[i+1 : min(i+1+below, len(lines))] {
			if l = strings.TrimSpace(edges.ReplaceAllString(l, "")); l == "" {
				break
			}
			text += " " + l
		}
		p.Options[want-1] = text
		if m[1] != "" {
			if p.at >= 0 {
				return nil
			}
			p.at = want - 1
		}
		first, below = i, 0
		want--
	}
	if want != 0 || p.at < 0 {
		return nil
	}
	// The last option may go on below as well.
	for _, l := range lines[end+1 : min(end+3, len(lines))] {
		if t := strings.TrimSpace(edges.ReplaceAllString(l, "")); t == "" || ruleLine.MatchString(l) || !strings.HasPrefix(edges.ReplaceAllString(l, ""), "  ") {
			break
		} else {
			p.Options[last-1] += " " + t
		}
	}
	// What it is about stands above, up to a line across the screen that has
	// something on both sides of it.
	from, seen := first, 0
	for from > 0 && first-from < maxPromptLines {
		l := lines[from-1]
		if ruleLine.MatchString(l) && !strings.ContainsAny(l, "╌╍┄┅") && seen > 1 {
			break
		}
		if strings.TrimSpace(edges.ReplaceAllString(l, "")) != "" {
			seen++
		}
		from--
	}
	p.Cut = from == 0 && seen > 1 && strings.TrimSpace(lines[0]) != ""
	var text []string
	for _, l := range lines[from:first] {
		if ruleLine.MatchString(l) {
			continue
		}
		l = strings.TrimRight(edges.ReplaceAllString(l, ""), " ")
		if l == "" && (len(text) == 0 || text[len(text)-1] == "") {
			continue
		}
		text = append(text, l)
	}
	// Codex draws no line above its question.
	for i := len(text) - 1; i > 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(text[i]), "Would you like to ") {
			text, p.Cut = text[i:], false
			break
		}
	}
	p.Text = strings.TrimRight(strings.Join(text, "\n"), "\n ")
	sum := sha256.Sum256([]byte(p.Text + "\x00" + strings.Join(p.Options, "\x00")))
	p.ID = hex.EncodeToString(sum[:8])
	return p
}

var errPromptGone = errors.New("the agent asks something else by now, look again")

// Answer chooses an option of the menu that the user has seen. It moves the
// mark there and looks at the screen again before it presses Enter, so nothing
// else can be confirmed by accident.
func (s *Session) Answer(id string, option int) error {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	now := func() *Prompt {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.screen == nil {
			return nil
		}
		return s.screen.prompt()
	}
	p := now()
	for end := time.Now().Add(300 * time.Millisecond); (p == nil || p.ID != id) && time.Now().Before(end); p = now() {
		time.Sleep(20 * time.Millisecond)
	}
	if p == nil || p.ID != id {
		return errPromptGone
	}
	if option < 0 || option >= len(p.Options) {
		return errors.New("there is no such option")
	}
	for try := 0; p.at != option; try++ {
		if try == 2*len(p.Options) {
			return errors.New("the menu does not react, answer it in the command line")
		}
		key, before := "\x1b[B", p.at
		if p.at > option {
			key = "\x1b[A"
		}
		s.mu.Lock()
		if s.scan.Mode(1) { // application cursor keys
			key = strings.Replace(key, "[", "O", 1)
		}
		s.mu.Unlock()
		if err := s.write([]byte(key)); err != nil {
			return err
		}
		// While it is drawn again the menu can be gone for a moment.
		for end := time.Now().Add(time.Second); (p == nil || p.ID != id || p.at == before) && time.Now().Before(end); p = now() {
			time.Sleep(20 * time.Millisecond)
		}
		if p == nil || p.ID != id {
			return errPromptGone
		}
	}
	return s.write([]byte("\r"))
}
