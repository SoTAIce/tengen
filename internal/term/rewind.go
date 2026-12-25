package term

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

var errNoRewind = errors.New("this version of the agent does not go back as expected")

// rewindRows and rewindCols let its list show enough of every message.
const rewindRows, rewindCols = 60, 160

// ForkBefore makes Antigravity go on in a new conversation, and lets that one
// forget the latest of its messages: said has them, the oldest first, and
// forked tells whether the new conversation is there. It has to be at rest, with
// nothing in its message line. What was said before stays in the old one.
//
// Its list is walked from the end, and every message on the way has to be the
// one that is expected there. Until the last Enter nothing is lost.
func (s *Session) ForkBefore(ctx context.Context, said []string, forked func() bool) error {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	if s.asks() {
		return ErrAsks
	}
	if len(said) == 0 {
		return errors.New("there is nothing to go back behind")
	}
	s.mu.Lock()
	cols, rows := s.cols, s.rows
	s.mu.Unlock()
	s.resize(max(cols, rewindCols), max(rows, rewindRows))
	defer s.resize(cols, rows)
	if err := s.write([]byte("/fork")); err != nil {
		return err
	}
	time.Sleep(400 * time.Millisecond) // it offers commands while one types
	if err := s.enter(); err != nil {
		return err
	}
	if !s.within(ctx, 20*time.Second, forked) {
		return errNoRewind
	}
	s.Settle(5 * time.Second)
	var at rewindMenu
	open := func() bool { at = s.rewindMenu(); return at.shown }
	for range 3 {
		s.write([]byte("\x1b"))
		time.Sleep(150 * time.Millisecond)
		s.write([]byte("\x1b"))
		if s.within(ctx, 3*time.Second, open) {
			break
		}
	}
	if !at.shown {
		return errNoRewind
	}
	leave := func(err error) error {
		s.write([]byte("\x1b"))
		return err
	}
	if at.item != "(current)" {
		return leave(errNoRewind)
	}
	for i := len(said) - 1; i >= 0; {
		was := at
		s.mu.Lock()
		up := "\x1b[A"
		if s.scan.Mode(1) { // application cursor keys
			up = "\x1bOA"
		}
		s.mu.Unlock()
		if err := s.write([]byte(up)); err != nil {
			return err
		}
		if !s.within(ctx, 3*time.Second, func() bool { at = s.rewindMenu(); return at.shown && at.item != "" && at.all != was.all }) {
			return leave(errNoRewind)
		}
		switch {
		case isShortFor(at.item, said[i]):
			i--
		case strings.HasPrefix(at.item, "/"): // a command, which is no message
		default:
			return leave(errNoRewind)
		}
	}
	time.Sleep(200 * time.Millisecond)
	if now := s.rewindMenu(); now != at { // once more, right before it counts
		return leave(errNoRewind)
	}
	if err := s.write([]byte("\r")); err != nil {
		return err
	}
	if !s.within(ctx, 10*time.Second, func() bool { return !s.rewindMenu().shown }) {
		return leave(errNoRewind)
	}
	return s.Settle(5 * time.Second)
}

func (s *Session) within(ctx context.Context, limit time.Duration, ok func() bool) bool {
	for end := time.Now().Add(limit); ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(end) || s.Info().Exited {
			break
		}
	}
	return false
}

// rewindMenu is the list of messages that Antigravity shows after Escape was
// pressed twice.
type rewindMenu struct {
	shown bool
	item  string // on which its cursor is
	all   string
}

func (s *Session) rewindMenu() rewindMenu {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.screen == nil || s.exited {
		return rewindMenu{}
	}
	return findRewind(s.screen.lines())
}

func findRewind(lines []string) (m rewindMenu) {
	begin, end := -1, -1
	for i, l := range lines {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "Rewind Conversation") {
			begin, end = i, -1
		} else if begin >= 0 && end < 0 && strings.HasPrefix(l, "Keyboard:") {
			end = i
		}
	}
	if end < 0 {
		return
	}
	list := slices.Clone(lines[begin:end])
	for i, l := range list {
		list[i] = strings.TrimRight(l, " ")
		if item, ok := strings.CutPrefix(l, "> "); ok && m.item == "" {
			m.item = strings.TrimSpace(item)
		}
	}
	m.shown, m.all = true, strings.Join(list, "\n")
	return
}

// isShortFor tells whether an entry of a list stands for a message: such a list
// has it on one line, and cuts it off.
func isShortFor(item, message string) bool {
	bare := func(s string) string { return strings.Join(strings.Fields(sanitize(s)), "") }
	a, cut := bare(item), false
	for _, dots := range []string{"...", "…"} {
		if !cut {
			a, cut = strings.CutSuffix(a, dots)
		}
	}
	b := bare(message)
	// What was asked of a summary is listed with its command.
	if !strings.HasPrefix(b, "/compact") {
		a = strings.TrimPrefix(a, "/compact")
	}
	return a != "" && (a == b || cut && strings.HasPrefix(b, a)) || bare(item) == b
}
