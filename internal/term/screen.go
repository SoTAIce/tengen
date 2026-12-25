package term

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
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

// suggestion returns what Claude Code offers as the next message: it stands in
// the empty message line, dim, with the cursor on its first letter.
func (s *screen) suggestion() (text string) {
	defer s.giveUp()
	if s.e == nil {
		return ""
	}
	for y := s.e.Height() - 1; y >= 0; y-- {
		if c := s.e.CellAt(0, y); c == nil || c.Content != "❯" {
			continue
		}
		var out strings.Builder
		for x := 2; x < s.e.Width(); x++ {
			c := s.e.CellAt(x, y)
			if c == nil || c.Width == 0 {
				continue
			}
			first := x == 2 && c.Style.Attrs&uv.AttrReverse != 0
			if !first && c.Style.Attrs&uv.AttrFaint == 0 && strings.TrimSpace(c.Content) != "" || x == 2 && !first {
				return ""
			}
			out.WriteString(c.Content)
		}
		text = strings.TrimSpace(out.String())
		if hints.MatchString(text) {
			return ""
		}
		return text
	}
	return ""
}

// hints are what Claude Code shows in the same place about itself.
var hints = regexp.MustCompile(`^(Try "|Press |Type |Use )`)

// Prompt is a menu in which an agent waits for a choice.
type Prompt struct {
	ID      string   `json:"id"` // of this one time that it is asked, see Session.stamp
	Text    string   `json:"text"`
	Cut     bool     `json:"cut,omitempty"` // it began above the top of the screen
	Why     string   `json:"why,omitempty"` // what the agent says a command is for
	Options []Option `json:"options"`
	Multi   bool     `json:"multi,omitempty"` // several options can be ticked
	key     string   // changes with everything that is shown
	loose   string   // the key without the last option, which changes while an answer is written there
	own     *string  // what stands where an own answer goes, nil if there is no place for it yet
	at      int      // the option that is marked now, or len(Options) for the submit row
	submit  bool     // there is such a row
	sure    bool     // the program says below which keys answer it
}

// Option is one line of a menu.
type Option struct {
	Label string `json:"label"`
	More  string `json:"more,omitempty"`  // what stands below it
	On    bool   `json:"on,omitempty"`    // it is ticked
	Write bool   `json:"write,omitempty"` // the user writes an answer
}

// Choice is an answer: one option, or some of them, or a text.
type Choice struct {
	Option  int    `json:"option"`
	Options []int  `json:"options"`
	Text    string `json:"text"`
}

var (
	optionLine = regexp.MustCompile(`^[\s│┃|]*([❯›>▶→•●]\s*)?([1-9])[.)]\s+(\S.*?)[\s│┃|]*$`)
	ruleLine   = regexp.MustCompile(`^[\s│┃]*[─━═╌╍┄┅▔▁╭╮╰╯┌┐└┘-]{8,}[\s│┃]*$`)
	checkbox   = regexp.MustCompile(`^(\[([ xX✓✔*]?)\]|[☐☑☒◯◉○◻◼])\s*`)
	writeIn    = regexp.MustCompile(`(?i)^(type something( else)?|write-in|other)\s*(\.{1,3}|…|:)?$`)
	ticks      = regexp.MustCompile(`\s*[✔✓☑☒☐]`)
	submitLine = regexp.MustCompile(`^[\s│┃|]*([❯›>▶→•●]\s*)?(?:Submit|Next)[\s│┃|]*$`)
	// menuKeys stand below a menu, and not below a text that looks like one.
	menuKeys   = regexp.MustCompile(`(?i)↑/↓|\b(enter|return) to (select|confirm|submit|continue)\b|\btab to amend\b|^\W*to add it, press\b|^\W*esc to (cancel|exit|reject)\W*$`)
	answerKeys = regexp.MustCompile(`(?i)^\s*enter submit\b.*\besc\b`)
	// asksToRun begins a question for permission. The command below it can hold
	// the same words, and lines across the screen, to look like another one.
	asksToRun   = regexp.MustCompile(`(?i)^\s*((bash|powershell) command|would you like to (run|make) the\b.*|requesting permission for:)\s*$`)
	hiddenLines = regexp.MustCompile(`(?i)[…⋯]\s*\(?\+?\d+ (more )?lines?\b`)
	edges       = regexp.MustCompile(`^\s*[│┃]\s?|\s*[│┃]\s*$`)
)

// maxPromptLines is how much is shown of what a menu is about.
const maxPromptLines = 200

// findPrompt looks for the last menu on the screen: options numbered from 1, of
// which one is marked.
func findPrompt(lines []string) *Prompt {
	for end := len(lines) - 1; end >= 0; end-- {
		if m := optionLine.FindStringSubmatch(lines[end]); m == nil || m[2] == "1" {
			continue
		}
		if p := menuEndingAt(lines, end); p != nil {
			return p
		}
	}
	if end := number(lines); end > 0 {
		return menuEndingAt(lines, end)
	}
	return nil
}

var (
	confirmLine = regexp.MustCompile(`(?i)^\W*(enter to confirm\b|to add it, press\b)`) // the second after any key
	plainOption = regexp.MustCompile(`^(\s*)([❯›]\s|  )(\S.*?)\s*$`)
	asksTrust   = regexp.MustCompile(`(?i)\btrust\b`)
)

// number gives the options of a menu without numbers some, so that it can be read
// like the others. Claude Code asks in that way whether it may trust a folder. It
// returns the line of the last option.
func number(lines []string) int {
	end := len(lines) - 1
	for end >= 0 && !confirmLine.MatchString(lines[end]) {
		end--
	}
	for end--; end >= 0 && strings.TrimSpace(lines[end]) == ""; end-- {
	}
	first := end + 1
	for first > 0 && strings.TrimSpace(lines[first-1]) != "" {
		first--
	}
	if n := end - first + 1; n < 2 || n > 4 || !asksTrust.MatchString(strings.Join(lines[:first], " ")) {
		return -1
	}
	marked, indent := 0, ""
	for i := first; i <= end; i++ {
		m := plainOption.FindStringSubmatch(lines[i])
		if m == nil || i > first && m[1] != indent {
			return -1
		}
		if indent = m[1]; m[2] != "  " {
			marked++
		}
	}
	if marked != 1 {
		return -1
	}
	for i := first; i <= end; i++ {
		m := plainOption.FindStringSubmatch(lines[i])
		lines[i] = fmt.Sprintf("%s%s%d. %s", m[1], m[2], i-first+1, m[3])
	}
	return end
}

func menuEndingAt(lines []string, end int) *Prompt {
	last, _ := strconv.Atoi(optionLine.FindStringSubmatch(lines[end])[2])
	p := &Prompt{Options: make([]Option, last), at: -1}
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
		o := &p.Options[want-1]
		o.Label = m[3]
		if box := checkbox.FindStringSubmatch(o.Label); box != nil {
			p.Multi = true
			o.On = strings.TrimSpace(box[2]) != "" || strings.ContainsAny(box[1], "☑☒◉◼")
			o.Label = o.Label[len(box[0]):]
		}
		o.Write = want == last && writeIn.MatchString(o.Label)
		// A long option goes on in the next lines, further in than its number. A
		// description looks the same.
		// Whatever stands between two options belongs to the first, however far in.
		var more []string
		for _, l := range lines[i+1 : min(i+1+below, len(lines))] {
			if l = strings.TrimSpace(edges.ReplaceAllString(l, "")); l != "" {
				more = append(more, l)
			}
		}
		o.More = strings.Join(more, " ")
		if m[1] != "" {
			if p.at >= 0 {
				return nil
			}
			p.at = want - 1
		}
		first, below = i, 0
		want--
	}
	if want != 0 {
		return nil
	}
	for i := end + 1; i < min(end+4, len(lines)); i++ {
		if m := submitLine.FindStringSubmatch(lines[i]); m != nil {
			p.submit = true
			if m[1] != "" && p.at < 0 {
				p.at = last
			}
			break
		}
	}
	if p.at < 0 {
		return nil
	}
	for _, l := range lines[end+1:] {
		p.sure = p.sure || menuKeys.MatchString(l)
	}
	p.Options[last-1].More = rest(lines[end+1 : min(end+3, len(lines))])
	p.own = ownAnswer(p.Options[last-1].Label, lines[end+1:min(end+10, len(lines))])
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
	p.Cut = from == 0 && seen > 1 && strings.TrimSpace(lines[0]) != "" || first-from == maxPromptLines
	heads, head := 0, 0
	for i, l := range lines[:first] {
		if asksToRun.MatchString(edges.ReplaceAllString(l, "")) {
			heads, head = heads+1, i
		}
	}
	if heads == 1 { // Codex draws no line above its question
		from, p.Cut = head, false
	} else if heads > 1 {
		p.Cut = true // one of them is not real
	}
	var text []string
	for _, l := range lines[from:first] {
		if ruleLine.MatchString(l) && (heads == 0 || !strings.Contains(l, "--")) {
			continue
		}
		p.Cut = p.Cut || hiddenLines.MatchString(l)
		l = strings.TrimRight(edges.ReplaceAllString(l, ""), " ")
		if l == "" && (len(text) == 0 || text[len(text)-1] == "") {
			continue
		}
		text = append(text, l)
	}
	for i := len(text) - 1; i > 0 && heads == 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(text[i]), "Would you like to ") {
			text, p.Cut = text[i:], false
			break
		}
	}
	p.Text = strings.TrimRight(strings.Join(text, "\n"), "\n ")
	// Ticks do not make it another question, nor does an answer that is being
	// written, for which the last option is.
	id := []string{ticks.ReplaceAllString(p.Text, ""), strconv.Itoa(last), strconv.FormatBool(p.Multi)}
	for _, o := range p.Options[:last-1] {
		id = append(id, o.Label, o.More)
	}
	p.loose = hash(id)
	if o := p.Options[last-1]; !o.Write {
		id = append(id, o.Label, o.More)
	}
	p.key = hash(id)
	p.ID = p.key
	return p
}

// ownAnswer reads an answer that is being written: in the line of the last
// option, or for "Write-in..." below a line that says so.
func ownAnswer(label string, below []string) *string {
	if !strings.HasPrefix(strings.ToLower(label), "write-in") {
		return &label
	}
	for i, l := range below {
		if strings.TrimSpace(edges.ReplaceAllString(l, "")) != "Your answer:" {
			continue
		}
		var out strings.Builder
		for _, l := range below[i+1:] {
			if ruleLine.MatchString(l) || answerKeys.MatchString(l) {
				break
			}
			out.WriteString(edges.ReplaceAllString(l, ""))
		}
		own := out.String()
		return &own
	}
	return nil
}

func hash(parts []string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:8])
}

var (
	errPromptGone = errors.New("the agent asks something else by now, look again")
	errNoReaction = errors.New("the menu does not react, answer it in the command line")
)

// rest joins the lines that belong to an option above them.
func rest(lines []string) string {
	var out []string
	for _, l := range lines {
		l = edges.ReplaceAllString(l, "")
		if strings.TrimSpace(l) == "" || !strings.HasPrefix(l, "  ") || submitLine.MatchString(l) || ruleLine.MatchString(l) {
			break
		}
		out = append(out, strings.TrimSpace(l))
	}
	return strings.Join(out, " ")
}

// menu is a menu that is being answered. It looks at the screen after every key,
// so nothing else can be confirmed by accident.
type menu struct {
	s       *Session
	p       *Prompt
	written bool // the last option is being changed by us
}

// dimmed is longer than Claude Code takes no answers after the window has got or
// lost the focus, so that nobody answers what they have not read. No option is
// marked then.
const dimmed = 800 * time.Millisecond

// wait looks until the menu is as it should be. While it is drawn again it can
// be gone for a moment.
func (m *menu) wait(limit time.Duration, ok func(*Prompt) bool) error {
	key, loose := m.p.key, m.p.loose
	begun := time.Now()
	for end := begun.Add(limit); ; time.Sleep(20 * time.Millisecond) {
		m.s.mu.Lock()
		var now *Prompt
		if m.s.screen != nil {
			now = m.s.screen.prompt()
		}
		m.s.mu.Unlock()
		same := now != nil && (now.key == key || m.written && now.loose == loose)
		if same && ok(now) {
			m.p = now
			return nil
		}
		if time.Now().After(end) {
			if now == nil && time.Since(begun) < limit+dimmed {
				continue
			}
			if !same {
				return errPromptGone
			}
			return errNoReaction
		}
	}
}

func (m *menu) moveTo(at int) error {
	for tries := 0; m.p.at != at; {
		key, before := "\x1b[B", m.p.at
		if before > at {
			key = "\x1b[A"
		}
		m.s.mu.Lock()
		if m.s.scan.Mode(1) { // application cursor keys
			key = strings.Replace(key, "[", "O", 1)
		}
		m.s.mu.Unlock()
		if err := m.s.write([]byte(key)); err != nil {
			return err
		}
		if err := m.wait(time.Second, func(p *Prompt) bool { return p.at != before }); err != nil {
			// The key was lost if it came at the wrong moment. Where the mark is
			// counts, so a second one does no harm.
			if tries++; errors.Is(err, errNoReaction) && tries < 3 {
				continue
			}
			return err
		}
	}
	return nil
}

func (m *menu) tick(i int, on bool) error {
	if m.p.Options[i].On == on {
		return nil
	}
	if err := m.moveTo(i); err != nil {
		return err
	}
	if err := m.s.write([]byte(" ")); err != nil {
		return err
	}
	return m.wait(time.Second, func(p *Prompt) bool { return p.Options[i].On == on })
}

// fill writes an answer of the user's own into the line that is there for it.
func (m *menu) fill(text string) error {
	at := slices.IndexFunc(m.p.Options, func(o Option) bool { return o.Write })
	if at < 0 {
		return errors.New("this question takes no text")
	}
	if err := m.moveTo(at); err != nil {
		return err
	}
	m.written = true
	if strings.HasPrefix(strings.ToLower(m.p.Options[at].Label), "write-in") { // it opens a line below first
		if err := m.s.write([]byte("\r")); err != nil {
			return err
		}
		if err := m.wait(time.Second, func(p *Prompt) bool { return p.at == at && p.own != nil }); err != nil {
			return err
		}
	}
	if err := m.s.write([]byte(text)); err != nil {
		return err
	}
	// It has to stand in its line before Enter sends it. Terminals break and pad
	// lines, so spaces do not count.
	bare := func(s string) string { return strings.Join(strings.Fields(s), "") }
	begin := []rune(bare(text))
	begin = begin[:min(len(begin), 12)]
	there := func(p *Prompt) bool {
		return p.at == at && p.own != nil && strings.HasPrefix(bare(*p.own), string(begin))
	}
	if err := m.wait(2*time.Second, there); err != nil {
		return err
	}
	// An Enter that follows typing at once is taken for a part of it.
	time.Sleep(200 * time.Millisecond)
	return m.wait(0, there)
}

// Answer gives the answer to the menu that the user has seen.
func (s *Session) Answer(id string, c Choice) error {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	key, _, _ := strings.Cut(id, ".")
	if !s.isOpen(id, false) {
		return errPromptGone
	}
	m := &menu{s: s, p: &Prompt{key: key}}
	// Whoever clicks on an answer has left the terminal, and Claude Code takes no
	// keys without the focus.
	s.mu.Lock()
	focus := s.scan.Mode(1004)
	s.mu.Unlock()
	if focus {
		if err := s.write([]byte("\x1b[I")); err != nil {
			return err
		}
		time.Sleep(150 * time.Millisecond) // until it has drawn that
	}
	if err := m.wait(300*time.Millisecond, func(*Prompt) bool { return true }); err != nil {
		return err
	}
	c.Text = strings.Join(strings.Fields(sanitize(c.Text)), " ")
	for _, i := range append([]int{c.Option}, c.Options...) {
		if i < 0 || i >= len(m.p.Options) {
			return errors.New("there is no such option")
		}
	}
	switch {
	case m.p.Multi:
		for i, o := range m.p.Options {
			if o.Write {
				continue
			}
			if err := m.tick(i, slices.Contains(c.Options, i)); err != nil {
				return err
			}
		}
		if c.Text != "" {
			if err := m.fill(c.Text); err != nil {
				return err
			}
		}
		if m.p.submit {
			if err := m.wait(time.Second, func(*Prompt) bool { return true }); err != nil {
				return err
			}
			if err := m.moveTo(len(m.p.Options)); err != nil {
				return err
			}
		}
	case c.Text != "":
		if err := m.fill(c.Text); err != nil {
			return err
		}
	case m.p.Options[c.Option].Write:
		return errors.New("write an answer first")
	default:
		if err := m.moveTo(c.Option); err != nil {
			return err
		}
	}
	// Once more, right before it counts.
	at := m.p.at
	if err := m.wait(0, func(p *Prompt) bool { return p.at == at }); err != nil {
		return err
	}
	if !s.isOpen(id, true) { // somebody was faster, and it asks for the same thing again
		return errPromptGone
	}
	return s.write([]byte("\r"))
}
