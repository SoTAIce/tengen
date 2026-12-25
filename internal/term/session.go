// Package term runs programs in pseudo-terminals and fans their output out to
// any number of viewers. Sessions belong to the daemon, not to a browser tab.
package term

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"tengen/internal/status"
)

const (
	scrollback   = 2 << 20
	viewerQueue  = 512
	quietAfter   = 3 * time.Second // no output for this long means a silent agent is idle
	settleFor    = 1500 * time.Millisecond
	echoWindow   = time.Second // output right after input is echo, not work
	killGrace    = 3 * time.Second
	drainTimeout = 500 * time.Millisecond
)

// An agent with a task that has not begun by now waits for a person.
var startGrace = 10 * time.Second

var answerDelay = 700 * time.Millisecond

// Status is the live state of a session as shown to people.
type Status struct {
	State    status.State `json:"state"`
	Kind     string       `json:"kind,omitempty"`
	Msg      string       `json:"msg,omitempty"`
	Progress int          `json:"progress,omitempty"`
	Children int          `json:"children,omitempty"`
	// Reported is true when the program told us, false when we guessed from output.
	Reported bool `json:"reported"`
}

type Options struct {
	Argv []string
	Dir  string
	Env  []string
	// Agent enables guessing working/idle from output for programs that do not
	// report their state. Plain shells leave it off.
	Agent bool
	// Suggests is set for an agent that shows what the user may say next.
	Suggests bool
	// Task is set when a reporting agent was started with something to do. Until
	// it reports work it is starting up, or stuck at a sign-in or a question.
	Task bool
	// Answered checks elsewhere whether the task was done, for versions of an
	// agent that do not report. It is called without locks held.
	Answered func() bool
	// Asked finds out elsewhere what a question for permission is about: the
	// program may not have reported it, or show only a part of it, and it reports
	// all in one line. msg is what it has reported. It returns what should stand for the text of the menu, or nothing
	// if that is all right, the words of a full report ("approve Bash: ls"), and
	// what the command is for.
	// It is called without locks held.
	Asked func(p *Prompt, msg string) (text, full, why string)
	// OnChange is called without locks held, after status, title or exit changes.
	OnChange func()
}

type viewer struct{ ch chan []byte }

type Session struct {
	opts Options
	pty  *process
	done chan struct{}

	inputMu  sync.Mutex // keeps one Send from interleaving with another
	endAside func()     // gives up a question that is asked beside the work

	mu         sync.Mutex
	out        []byte
	truncated  bool
	scan       status.Scanner
	records    status.Records
	guess      status.State
	quiet      *time.Timer
	titled     status.State // from the window title, empty if it says nothing
	asking     bool         // it rests though its last request has no answer
	stopped    bool         // the user has stopped it, and typed nothing since: no answer is missing
	checking   bool
	began      bool
	started    time.Time
	grace      *time.Timer
	graceFor   time.Duration
	lastInput  time.Time
	lastOutput time.Time
	title      string
	viewers    map[*viewer]struct{}
	owner      *viewer
	cols, rows uint16
	exited     bool
	exitCode   int
	reply      []byte
	screen     *screen   // nil for a plain shell
	prompt     *Prompt   // the menu an agent waits in
	key, loose string    // of that menu
	nonce      string    // of this one time that it is asked
	spent      time.Time // when it was answered, zero if it was not
	found      *Status   // that menu, if only the screen tells that it waits
	foundID    string
	asked      askedFor
	gone       int       // how often it was not there any more
	lost       time.Time // since when the menu takes no answers, zero if it does
	restAt     time.Time // when the title said that it rests now
	drewAt     time.Time // when it last wrote to the screen
	next       string    // the message that Claude Code suggests
	look       *time.Timer
	looking    bool // it is about to fire
	last       Status
	lastTitle  string
}

func Start(o Options) (*Session, error) {
	if len(o.Argv) == 0 {
		return nil, errors.New("empty command")
	}
	s := &Session{
		opts: o, done: make(chan struct{}), viewers: map[*viewer]struct{}{},
		cols: 120, rows: 32, guess: status.Idle, started: time.Now(), graceFor: startGrace,
	}
	s.scan.Events = status.Events{
		Report: func(r status.Report) {
			s.records.Apply(r)
			if s.reportedLocked().State != status.Blocked || !s.spent.IsZero() {
				s.nonce = "" // what it asks after this is another question, even in the same words
			}
			if r.Clear && r.ID == "" { // the installer hands over to the agent
				s.began, s.started = false, time.Now()
				if s.grace != nil {
					s.grace.Reset(s.graceFor)
				}
			}
		},
		Query: func() { s.reply = append(s.reply, status.QueryReply...) },
		Title: func(t string) {
			s.title = t
			if st, ok := status.FromTitle(t); ok && s.opts.Agent {
				if st == status.Idle {
					if s.titled == status.Working {
						s.restAt = time.Now()
						time.AfterFunc(restFor+10*time.Millisecond, s.notifyIfChanged)
					}
					if s.began {
						st = status.Done
					}
				}
				s.titled = st
			}
		},
		PromptStart: s.records.EndProgram,
		Reset:       s.records.Reset,
		Bell: func() {
			if s.opts.Agent {
				s.guess = status.Done
			}
		},
	}
	if o.Agent {
		s.screen = newScreen(s.cols, s.rows)
	}
	var err error
	if s.pty, err = startProcess(o, s.cols, s.rows); err != nil {
		return nil, err
	}
	s.last = s.statusLocked()
	if o.Task {
		s.grace = time.AfterFunc(s.graceFor, s.notifyIfChanged)
	}
	readDone := make(chan struct{})
	go s.readLoop(readDone)
	go s.waitLoop(readDone)
	return s, nil
}

func (s *Session) readLoop(readDone chan struct{}) {
	defer close(readDone)
	buf := make([]byte, 32<<10)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.handleOutput(append([]byte(nil), buf[:n]...))
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) waitLoop(readDone chan struct{}) {
	code := s.pty.wait()
	go s.pty.ended()
	// A background child may keep the terminal open, so do not wait forever.
	select {
	case <-readDone:
	case <-time.After(drainTimeout):
	}
	s.mu.Lock()
	s.exited, s.exitCode = true, code
	if s.quiet != nil {
		s.quiet.Stop()
	}
	if s.grace != nil {
		s.grace.Stop()
	}
	for v := range s.viewers {
		close(v.ch)
	}
	s.viewers = map[*viewer]struct{}{}
	s.prompt = nil
	if s.screen != nil {
		s.screen.close()
		s.screen = nil
	}
	s.mu.Unlock()
	s.pty.close()
	close(s.done)
	s.notify()
}

func (s *Session) handleOutput(p []byte) {
	s.mu.Lock()
	s.out = append(s.out, p...)
	s.lastOutput = time.Now()
	if len(s.out) > scrollback+scrollback/4 {
		cut := len(s.out) - scrollback
		// Start at a line so the replay does not begin inside an escape sequence.
		for i := cut; i < len(s.out) && i < cut+8192; i++ {
			if s.out[i] == '\n' {
				cut = i + 1
				break
			}
		}
		s.out = append([]byte(nil), s.out[cut:]...)
		s.truncated = true
	}
	if s.opts.Agent && time.Since(s.lastInput) > echoWindow {
		s.guess = status.Working
		if s.quiet == nil {
			s.quiet = time.AfterFunc(quietAfter, s.wentQuiet)
		} else {
			s.quiet.Reset(quietAfter)
		}
	}
	s.scan.Write(p)
	s.drewAt = time.Now()
	if s.screen != nil {
		s.screen.write(p)
		if !s.spent.IsZero() {
			if now := s.screen.prompt(); now == nil || now.loose != s.loose {
				s.nonce = ""
			}
		}
		if s.look == nil {
			s.look = time.AfterFunc(lookAfter, s.lookForPrompt)
		} else if s.found == nil { // else soon, or it would seem to wait while it draws all the time
			s.look.Reset(lookAfter)
		} else if !s.looking {
			s.looking = true
			s.look.Reset(lookAfter)
		}
	}
	reply := s.reply
	s.reply = nil
	for v := range s.viewers {
		select {
		case v.ch <- p:
		default: // too slow: drop it, the client reconnects and gets a fresh replay
			delete(s.viewers, v)
			close(v.ch)
		}
	}
	s.mu.Unlock()
	if len(reply) > 0 {
		s.pty.Write(reply)
	}
	s.notifyIfChanged()
}

// lookAfter is how long the screen has to rest before a menu on it counts.
const lookAfter = 120 * time.Millisecond

// restFor is how long the title has to say that an agent rests before it is
// taken for done: it says the same when a menu is about to appear.
const restFor = time.Second

// setups are menus from before the work begins.
var setups = regexp.MustCompile(`(?i)\b(log ?in|sign ?in|trust|theme|text style|api key)\b`)

// findWait looks for a menu on the screen of an agent that does not report,
// because its version cannot, or because the console keeps its reports, as
// those of Windows can.
func (s *Session) findWait() {
	s.mu.Lock()
	s.looking = false
	var p *Prompt
	if s.screen != nil && !s.exited && !s.reportsLocked() {
		if p = s.screen.prompt(); p != nil && !p.sure {
			p = nil
		}
	}
	switch {
	case p == nil && s.found != nil && !s.reportsLocked() && !s.exited && time.Duration(s.gone)*lookAfter < dimmed: // it may only be drawn again
		s.gone++
		s.looking = true
		s.look.Reset(lookAfter)
		s.mu.Unlock()
		return
	case p == nil:
		s.found, s.foundID, s.gone = nil, "", 0
		s.mu.Unlock()
		return
	case s.foundID == p.key:
		s.gone = 0
		s.mu.Unlock()
		return
	}
	now := &Status{State: status.Blocked, Kind: "question"}
	switch {
	case permits.MatchString(p.Text):
		now.Kind = "permission"
	case !s.began && setups.MatchString(p.Text):
		now.Kind = "setup"
	}
	s.found, s.foundID, s.gone = now, p.key, 0
	s.mu.Unlock()
}

// askedFor is what Asked has found out about a menu.
type askedFor struct{ id, text, msg, why string }

// readMenu returns the menu in which a blocked agent waits, with all that is
// known about it. It is called with mu held, which it gives up for a while.
func (s *Session) readMenu() *Prompt {
	for range 3 {
		st := s.statusLocked()
		if s.screen == nil || st.State != status.Blocked {
			return nil
		}
		p := s.screen.prompt()
		if p == nil || s.opts.Asked == nil || st.Kind != "permission" || s.screen.clipped {
			return p
		}
		if s.asked.id == p.key {
			p.Why = s.asked.why
			if s.asked.text != "" {
				p.Text, p.Cut = s.asked.text, false
			}
			return p
		}
		s.mu.Unlock()
		text, msg, why := s.opts.Asked(p, st.Msg)
		s.mu.Lock()
		s.asked = askedFor{p.key, text, msg, why} // and look again, for time has passed
	}
	return nil
}

// lookForPrompt keeps the menu up to date in which a blocked agent waits.
func (s *Session) lookForPrompt() {
	s.findWait()
	defer s.notifyIfChanged()
	s.mu.Lock()
	menu := s.readMenu()
	before, next := s.prompt, s.next
	if menu != nil || before == nil || s.exited || s.look == nil || s.statusLocked().State != status.Blocked {
		s.lost = time.Time{}
	} else if s.lost.IsZero() || time.Since(s.lost) < dimmed { // it takes no answers for a moment
		if s.lost.IsZero() {
			s.lost = time.Now()
		}
		menu = before
		s.look.Reset(lookAfter)
	}
	s.prompt, s.next = s.stamp(menu), ""
	if s.screen != nil && s.opts.Suggests && s.statusLocked().State == status.Done {
		s.next = s.screen.suggestion()
	}
	changed := next != s.next || (before == nil) != (s.prompt == nil) || before != nil && (before.ID != s.prompt.ID || before.Cut != s.prompt.Cut)
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

// stays is how long a menu may still stand there after it was answered. After
// that the answer was lost, or it asks for the same thing again.
const stays = 3 * time.Second

// stamp gives a menu the ID for this one time that it is asked. An answer can
// come late, from a phone for example, and must not count for the next question
// in the same words. While an answer is written into its last line it is still
// the same question. Others may hold p by now, so it is not changed. It is
// called with mu held.
func (s *Session) stamp(p *Prompt) *Prompt {
	if p == nil {
		s.nonce = ""
		return nil
	}
	if s.nonce == "" || s.loose != p.loose || !s.spent.IsZero() && time.Since(s.spent) >= stays {
		var b [8]byte
		rand.Read(b[:])
		s.nonce, s.spent = hex.EncodeToString(b[:]), time.Time{}
	}
	s.key, s.loose = p.key, p.loose
	now := *p
	now.ID = p.key + "." + s.nonce
	return &now
}

// spend makes the ID of the menu useless, since it is being answered.
func (s *Session) spend() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spendLocked()
}

func (s *Session) spendLocked() {
	if s.nonce != "" && s.spent.IsZero() {
		s.spent = time.Now()
		time.AfterFunc(stays+lookAfter, s.lookForPrompt)
	}
}

// isOpen tells whether the question with this ID still waits for its answer. It
// is taken at once if that is about to be given; what is on the screen has been
// compared by then.
func (s *Session) isOpen(id string, take bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nonce == "" || !s.spent.IsZero() || !strings.HasSuffix(id, "."+s.nonce) || !take && id != s.key+"."+s.nonce {
		return false
	}
	if take {
		s.spendLocked()
	}
	return true
}

// answers finds keys that can answer a menu.
var answers = regexp.MustCompile(`^(?i:[1-9yn]|\x1b)$|[\r\n\x03]`)

func (s *Session) wentQuiet() {
	s.mu.Lock()
	unsure := s.opts.Task && !s.began
	s.mu.Unlock()
	answered := unsure && s.opts.Answered != nil && s.opts.Answered()
	s.mu.Lock()
	s.began = s.began || answered
	if s.guess == status.Working {
		s.guess = status.Done
	}
	s.mu.Unlock()
	s.notifyIfChanged()
}

func (s *Session) statusLocked() Status {
	st := s.reportedLocked()
	if st.Reported && (st.State == status.Working || st.State == status.Done || st.State == status.Error) || !st.Reported && st.Kind == "permission" {
		s.began = true // it asks to be allowed something, so it has got its task; Codex reports its question about trust like this
	}
	if s.opts.Task && !s.began && !s.exited && st.State != status.Blocked {
		if time.Since(s.started) < s.graceFor {
			return Status{State: status.Working}
		}
		return Status{State: status.Blocked, Kind: "setup"}
	}
	return st
}

func (s *Session) reportedLocked() Status {
	if r, ok := s.records.Waiting(); ok {
		return Status{State: r.State, Kind: r.Kind, Msg: r.Msg, Children: s.records.ActiveChildren(), Reported: true}
	}
	if r, ok := s.records.Root(); ok {
		st := Status{State: r.State, Kind: r.Kind, Msg: r.Msg, Children: s.records.ActiveChildren(), Reported: true}
		if r.Progress > 0 {
			st.Progress = r.Progress
		}
		return st
	}
	if s.found != nil {
		return *s.found
	}
	st := s.restLocked()
	if s.titled != "" && (st == status.Done || st == status.Idle) && time.Since(s.restAt) < restFor {
		return Status{State: status.Working}
	}
	if s.asking && st != status.Working && st != status.Blocked {
		if s.prompt != nil && permits.MatchString(s.prompt.Text) {
			return Status{State: status.Blocked, Kind: "permission"}
		}
		return Status{State: status.Blocked, Kind: "question"}
	}
	return Status{State: st, Reported: s.titled != ""}
}

func (s *Session) notifyIfChanged() {
	s.mu.Lock()
	st := s.statusLocked()
	if check := s.opts.Answered != nil && s.began && !s.exited && !s.checking && !s.reportsLocked(); check && (st.State == status.Done || st.State == status.Idle) {
		s.checking = true
		go s.checkAnswer()
	}
	changed := st != s.last || s.title != s.lastTitle
	if st.State != status.Done {
		s.next = ""
	}
	if s.screen != nil && (st.State == status.Blocked) != (s.last.State == status.Blocked) {
		if s.look != nil {
			s.look.Reset(lookAfter)
		}
		if st.State != status.Blocked {
			s.prompt, s.nonce = nil, ""
		}
	}
	s.last, s.lastTitle = st, s.title
	s.mu.Unlock()
	if changed {
		s.notify()
	}
}

// reportsLocked tells whether the agent itself says what it does.
func (s *Session) reportsLocked() bool {
	_, ok := s.records.Root()
	return ok
}

// checkAnswer finds out why an agent that does not report is at rest: it has
// answered, or it waits for the user. Transcripts are written with some delay.
func (s *Session) checkAnswer() {
	for try := 1; ; try++ {
		time.Sleep(answerDelay * time.Duration(min(try, 4)))
		answered := s.opts.Answered()
		s.mu.Lock()
		st := s.restLocked()
		over := answered || s.exited || s.stopped || s.reportsLocked() || st == status.Working || st == status.Blocked
		s.asking = !over && try >= 3
		s.checking = !over
		s.mu.Unlock()
		s.notifyIfChanged()
		if over {
			return
		}
	}
}

// restLocked is the state as guessed from title and output.
func (s *Session) restLocked() status.State {
	if s.titled != "" {
		return s.titled
	}
	return s.guess
}

func (s *Session) notify() {
	if s.opts.OnChange != nil {
		s.opts.OnChange()
	}
}

// Info is a snapshot of a session.
type Info struct {
	Status   Status
	Title    string
	Exited   bool
	ExitCode int
	Prompt   *Prompt
	Next     string // the message that the agent suggests to the user
}

func (s *Session) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.statusLocked()
	if s.prompt != nil && st.Kind == "permission" && s.asked.id == s.prompt.key && s.asked.msg != "" {
		st.Msg = s.asked.msg
	}
	return Info{st, s.title, s.exited, s.exitCode, s.prompt, s.next}
}

// Done is closed after the program has exited and its output was delivered.
func (s *Session) Done() <-chan struct{} { return s.done }

// Viewer is one attached screen.
type Viewer struct {
	Replay     []byte
	Output     <-chan []byte // closed when the program exits or the viewer lags
	Cols, Rows uint16
	s          *Session
	v          *viewer
}

func (s *Session) Attach() *Viewer {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := &viewer{ch: make(chan []byte, viewerQueue)}
	replay := append([]byte(nil), s.out...)
	if s.truncated {
		replay = append(s.scan.ModePrefix(), replay...)
	}
	if s.exited {
		close(v.ch)
	} else {
		s.viewers[v] = struct{}{}
		s.owner = v
	}
	return &Viewer{Replay: replay, Output: v.ch, Cols: s.cols, Rows: s.rows, s: s, v: v}
}

func (v *Viewer) Close() {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	if _, ok := v.s.viewers[v.v]; ok {
		delete(v.s.viewers, v.v)
		close(v.v.ch)
	}
	if v.s.owner == v.v {
		v.s.owner = nil
		for other := range v.s.viewers {
			v.s.owner = other
			break
		}
	}
}

// Focus makes this viewer the one whose size and terminal replies count.
func (v *Viewer) Focus() {
	v.s.mu.Lock()
	if _, ok := v.s.viewers[v.v]; ok {
		v.s.owner = v.v
	}
	v.s.mu.Unlock()
}

func (v *Viewer) Resize(cols, rows uint16) {
	if cols < 2 || rows < 2 || cols > 1000 || rows > 1000 {
		return
	}
	v.s.mu.Lock()
	apply := v.s.owner == v.v
	v.s.mu.Unlock()
	if apply {
		v.s.resize(cols, rows)
	}
}

func (s *Session) resize(cols, rows uint16) {
	s.mu.Lock()
	apply := !s.exited && (cols != s.cols || rows != s.rows)
	if apply {
		s.cols, s.rows = cols, rows
		if s.screen != nil {
			s.screen.resize(cols, rows)
			if s.look != nil {
				s.look.Reset(lookAfter)
			}
		}
	}
	s.mu.Unlock()
	if apply {
		s.pty.resize(cols, rows)
	}
}

// Answers a terminal emulator generates by itself: cursor position, device
// attributes, mode reports, focus, colour and DCS replies.
var autoReply = regexp.MustCompile(`^(\x1b\[[?>]?[\d;]*(c|R|n|\$y)|\x1b\[[IO]|\x1b\]\d+;[^\x07\x1b]*(\x07|\x1b\\)|\x1bP[^\x1b]*\x1b\\)+$`)

// Input forwards keystrokes. With several screens attached every emulator
// answers the same query, so only the owner's automatic replies get through.
func (v *Viewer) Input(p []byte) error {
	if autoReply.Match(p) {
		v.s.mu.Lock()
		owner := v.s.owner == v.v
		v.s.mu.Unlock()
		if !owner {
			return nil
		}
		_, err := v.s.pty.Write(p)
		return err
	}
	if answers.Match(p) {
		v.s.spend()
	}
	return v.s.write(p)
}

func (s *Session) write(p []byte) error {
	s.mu.Lock()
	s.lastInput = time.Now()
	s.stopped = false
	exited := s.exited
	s.mu.Unlock()
	if exited {
		return errors.New("terminal has exited")
	}
	_, err := s.pty.Write(p)
	return err
}

// Interrupt presses Escape, with which all agents stop what they are doing.
func (s *Session) Interrupt() error {
	s.mu.Lock()
	if s.endAside != nil { // or it would only close that
		s.endAside()
	}
	s.mu.Unlock()
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	s.spend()
	err := s.write([]byte("\x1b"))
	s.mu.Lock()
	s.stopped, s.asking = err == nil, false
	s.mu.Unlock()
	return err
}

// Settle waits until the program has drawn its screen and stopped changing it.
func (s *Session) Settle(limit time.Duration) error {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		s.mu.Lock()
		still, exited := !s.lastOutput.IsZero() && time.Since(s.lastOutput) > settleFor, s.exited
		s.mu.Unlock()
		if exited {
			return errors.New("the program has exited")
		}
		if still {
			return nil
		}
	}
	return errors.New("the program is still starting, try again in a moment")
}

// Send delivers a message as a person would: the first line is typed, the rest
// is pasted, then Enter. Agents may treat pasted text as mere material and only
// follow typed words, so the request belongs on the first line.
func (s *Session) Send(text string) error {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	text = strings.TrimSpace(sanitize(text))
	if text == "" {
		return errors.New("empty message")
	}
	s.mu.Lock()
	paste := s.scan.Mode(2004)
	s.mu.Unlock()
	if s.asks() {
		return ErrAsks
	}
	first, rest, multi := strings.Cut(text, "\n")
	if multi && !paste {
		// Without bracketed paste each newline would submit on its own.
		first, multi = strings.Join(strings.Fields(text), " "), false
	}
	if err := s.write([]byte(first)); err != nil {
		return err
	}
	if multi {
		time.Sleep(50 * time.Millisecond)
		if err := s.write([]byte("\x1b[200~\n" + rest + "\x1b[201~")); err != nil {
			return err
		}
	}
	// TUIs take text in asynchronously, some of them letter by letter, and can
	// drop an Enter that comes too soon.
	time.Sleep(200*time.Millisecond + min(time.Duration(len(text))*time.Millisecond/4, time.Second))
	s.settle(len(text) > 300)
	if s.asks() { // since a moment ago, and Enter would say yes
		go s.enterLater()
		return nil
	}
	return s.enter()
}

// ErrAsks is returned for messages to a program that asks for permission.
var ErrAsks = errors.New("the agent waits for an answer first")

// asks tells whether Enter would answer a question for permission. The question
// can be on the screen a moment before the program reports it. When no report
// comes it is an old one, or a text that looks alike.
func (s *Session) asks() bool {
	for end := time.Now().Add(time.Second); ; time.Sleep(20 * time.Millisecond) {
		s.mu.Lock()
		st, shown := s.statusLocked(), false
		if s.screen != nil && st.State == status.Working && !s.exited {
			p := s.screen.prompt()
			shown = p != nil && permits.MatchString(p.Text)
		}
		exited := s.exited
		s.mu.Unlock()
		if exited || !shown || time.Now().After(end) {
			return !exited && st.State == status.Blocked && st.Kind == "permission"
		}
	}
}

var permits = regexp.MustCompile(`(?im)^\s*(do you want to [^\n]*\?|run this command\?|allow [^\n]*\?|would you like to (run|make) the\b.*)\s*$`)

// enterLater sends what was typed once the question that came in between is
// answered.
func (s *Session) enterLater() {
	for clear := 0; clear < 8; time.Sleep(50 * time.Millisecond) {
		clear++
		if s.asks() {
			clear = 0
		}
		if s.Info().Exited {
			return
		}
	}
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	if s.asks() {
		go s.enterLater()
		return
	}
	s.enter()
}

func (s *Session) enter() error {
	s.spend()
	err := s.write([]byte("\r"))
	// What follows Enter is work, not echo.
	s.mu.Lock()
	s.lastInput = time.Time{}
	s.mu.Unlock()
	return err
}

// settle waits until the program has drawn what was typed. While it works it
// draws all the time, so that has an end.
func (s *Session) settle(long bool) {
	for end := time.Now().Add(15 * time.Second); long && time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		s.mu.Lock()
		still := time.Since(s.drewAt) > 250*time.Millisecond || s.exited
		if s.statusLocked().State == status.Working && time.Until(end) > 2*time.Second {
			end = time.Now().Add(2 * time.Second)
		}
		s.mu.Unlock()
		if still {
			return
		}
	}
}

// sanitize removes control characters so text cannot end a paste early or
// press keys.
func sanitize(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, text)
}

// Text returns the recent output without escape sequences.
func (s *Session) Text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return StripANSI(string(s.out))
}

var ansi = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[PX^_][^\x1b]*\x1b\\|\x1b[ -/]*[0-~]|[\x00-\x08\x0b-\x1a\x1c-\x1f\x7f]`)

// TUIs often move the cursor right instead of printing spaces.
var cursorRight = regexp.MustCompile(`\x1b\[(\d{0,3})C`)

func StripANSI(in string) string {
	in = cursorRight.ReplaceAllStringFunc(in, func(m string) string {
		n, _ := strconv.Atoi(m[2 : len(m)-1])
		return strings.Repeat(" ", max(n, 1))
	})
	return ansi.ReplaceAllString(strings.ReplaceAll(in, "\r\n", "\n"), "")
}

// Stop asks the program and all it started to end, and kills them if they do not.
func (s *Session) Stop() {
	select {
	case <-s.done:
		return
	default:
	}
	s.pty.hangup()
	select {
	case <-s.done:
	case <-time.After(killGrace):
		s.pty.kill()
		<-s.done
	}
}
