package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

const (
	asideLimit   = 3 * time.Minute
	compactLimit = 8 * time.Minute
	maxAsides    = 30
	minCompactAt = 100_000 // less is refused by Claude Code
)

// compactedText lets an agent go on that was interrupted for a summary.
const compactedText = "[Tengen] You were interrupted for a moment so that your context could be summarized."

const goOnText = compactedText + " Go on with the work exactly where you stopped. Do not start over, and do not report before it is done."

// Context is how much of a conversation a model has before it.
type Context struct {
	Used int `json:"used"`
	Room int `json:"room,omitempty"` // 0 if that is not known
	At   int `json:"at,omitempty"`   // the CLI makes a summary by itself then
}

// besides is what goes on beside the work of an agent. Keys are terminal ids,
// h.mu is the lock.
type besides struct {
	asking     map[string]*store.Aside
	compacting map[string]context.CancelFunc
	rewinding  map[string]bool
	opened     map[string]string         // the conversation that Antigravity has come to meanwhile
	spent      map[string]*result.Tokens // what is put away, see TerminalView
	contexts   map[string]result.Turn    // Holds, Room, Model and Compacted of the latest turn
}

func newBesides() besides {
	return besides{map[string]*store.Aside{}, map[string]context.CancelFunc{}, map[string]bool{}, map[string]string{}, map[string]*result.Tokens{}, map[string]result.Turn{}}
}

func canAside(agent string) bool {
	return agent == "claude" || agent == "codex" || agent == "antigravity"
}

// occupied tells whether something is done to an agent beside its work that has
// to end before anybody judges it.
func (h *Hub) occupied(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.besides.asking[id] != nil || h.besides.compacting[id] != nil || h.besides.rewinding[id]
}

func (h *Hub) compacts(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.besides.compacting[id] != nil
}

// contextOf is called with h.mu held.
func (h *Hub) contextOf(t store.Terminal) *Context {
	last := h.besides.contexts[t.ID]
	c := Context{Used: last.Holds, Room: last.Room}
	if t.Agent == "antigravity" {
		c.Used, c.Room = h.tokens.context(t.ID)
	}
	if t.Agent == "claude" {
		model := last.Model
		if strings.HasSuffix(t.Model, "[1m]") || model == "" {
			model = t.Model
		}
		c.Room, c.At = h.agents.Window(t.Agent, model, t.Account)
	}
	if t.CompactSet > 0 && (c.Room == 0 || t.CompactSet < c.Room) {
		c.At = t.CompactSet
	}
	if c.Used == 0 && last.Compacted == 0 {
		return nil
	}
	return &c
}

// ready opens the conversation of an agent that has stopped, without a new
// message. It tells whether it had to.
func (h *Hub) ready(ctx context.Context, id string) (opened bool, err error) {
	if s, err := h.session(id); err == nil && !s.Info().Exited {
		return false, nil
	}
	t, err := h.terminal(id)
	if err != nil {
		return false, err
	}
	if err := h.canContinue(t); err != nil {
		return false, err
	}
	if err := h.Restart(id, true); err != nil {
		return false, err
	}
	s, err := h.session(id)
	if err != nil {
		return true, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return true, h.settled(ctx, id, s)
}

// Aside asks an agent something that has nothing to do with the course of its
// work: that goes on, and the conversation does not keep it.
func (h *Hub) Aside(id, question string) error {
	question = strings.TrimSpace(question)
	if question == "" {
		return errors.New("empty message")
	}
	t, err := h.terminal(id)
	if err != nil {
		return err
	}
	if !canAside(t.Agent) {
		return fmt.Errorf("%s cannot be asked beside its work", h.agents.Get(t.Agent).Name)
	}
	if x, _ := h.view(id); x.Running && x.Status.State == status.Blocked && t.Agent != "codex" {
		return errors.New("the agent waits for an answer first")
	}
	a := &store.Aside{At: time.Now(), Ask: cutAt(question, 4000)}
	h.mu.Lock()
	if h.besides.rewinding[id] {
		h.mu.Unlock()
		return errRewinding
	}
	busy, compacting := h.besides.asking[id] != nil, h.besides.compacting[id] != nil
	if !busy && !compacting {
		h.besides.asking[id] = a
	}
	h.mu.Unlock()
	switch {
	case compacting:
		return errCompacting
	case busy:
		return errors.New("it still answers another question like this")
	}
	h.changed()
	go func() {
		ctx, cancel := context.WithTimeout(h.checks, asideLimit)
		defer cancel()
		answer, err := h.askAside(ctx, t, a.Ask)
		done := *a
		done.Answer, done.Took = answer, int(time.Since(a.At).Seconds())
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("it took too long")
		} else if errors.Is(err, context.Canceled) {
			err = errors.New("stopped")
		}
		if err != nil {
			done.Error = err.Error()
		}
		h.editTerminal(id, func(t *store.Terminal) {
			t.Asides = append(t.Asides, done)
			if n := len(t.Asides) - maxAsides; n > 0 {
				t.Asides = slices.Clone(t.Asides[n:])
			}
		})
		h.mu.Lock()
		delete(h.besides.asking, id)
		h.mu.Unlock()
		h.changed()
	}()
	return nil
}

// CloseAside puts a question on the side out of sight, or shows it again.
func (h *Hub) CloseAside(id string, at time.Time, closed bool) error {
	found := false
	err := h.editTerminal(id, func(t *store.Terminal) {
		t.Asides = slices.Clone(t.Asides)
		for i := range t.Asides {
			if t.Asides[i].At.Equal(at) {
				t.Asides[i].Closed, found = closed, true
			}
		}
	})
	if err != nil {
		return err
	}
	if !found {
		return errNotFound
	}
	h.changed()
	return nil
}

func (h *Hub) askAside(ctx context.Context, t store.Terminal, question string) (string, error) {
	if t.Agent == "codex" {
		if err := h.canContinue(t); err != nil {
			return "", errors.New("its conversation has not begun yet")
		}
		t, err := h.terminal(t.ID) // with the id that was found
		if err != nil {
			return "", err
		}
		w, _, err := h.workspace(t.WorkspaceID)
		if err != nil {
			return "", err
		}
		env, err := h.agents.WithAccount(h.withPrograms(cleanEnv(os.Environ())), t.Agent, t.Account)
		if err != nil {
			return "", err
		}
		return h.agents.CodexAside(ctx, t.SessionID, t.Model, w.Path, env, question)
	}
	opened, err := h.ready(ctx, t.ID)
	if opened {
		defer h.rest(t.ID)
	}
	if err != nil {
		return "", err
	}
	s, err := h.session(t.ID)
	if err != nil {
		return "", err
	}
	return s.Aside(ctx, question)
}

// rest ends an agent again that was only opened for a moment.
func (h *Hub) rest(id string) {
	x, ok := h.view(id)
	if ok && x.Running && x.Status.State != status.Working && !h.isActive(id) {
		h.stopSessions([]string{id})
	}
}

var errCompacting = errors.New("its context is being summarized, wait a moment")

// Compact replaces the conversation that an agent has before it by a summary.
// One at work is interrupted for that and goes on by itself afterwards. keep is
// what the summary must not lose, for the CLIs that take that.
func (h *Hub) Compact(id, keep string) error {
	t, err := h.terminal(id)
	if err != nil {
		return err
	}
	if !canAside(t.Agent) {
		return fmt.Errorf("the context of %s cannot be summarized from here", h.agents.Get(t.Agent).Name)
	}
	x, _ := h.view(id)
	switch {
	case x.Running && x.Status.State == status.Blocked:
		return errors.New("the agent waits for an answer first")
	case x.Question != "":
		return errors.New("it waits for the answer of its lead first")
	}
	turns, err := h.Result(id)
	if err != nil {
		return err
	}
	if len(turns) == 0 {
		return errors.New("its conversation has not begun yet")
	}
	ctx, cancel := context.WithTimeout(h.checks, compactLimit)
	h.mu.Lock()
	if h.besides.rewinding[id] {
		h.mu.Unlock()
		cancel()
		return errRewinding
	}
	busy, asking := h.besides.compacting[id] != nil, h.besides.asking[id] != nil
	if !busy && !asking {
		h.besides.compacting[id] = cancel
	}
	h.mu.Unlock()
	if busy || asking {
		cancel()
		if asking {
			return errors.New("it still answers a question beside its work")
		}
		return errCompacting
	}
	h.changed()
	go func() {
		defer cancel()
		before := turns[len(turns)-1]
		h.mu.Lock()
		was := h.contextOf(t)
		h.mu.Unlock()
		worked, err := h.compact(ctx, t, before, strings.Join(strings.Fields(keep), " "))
		log := t.ID
		helper := ""
		if t.Parent != "" {
			log, helper = t.Parent, t.ID
		}
		h.Result(id)
		h.mu.Lock()
		now := h.contextOf(t)
		h.mu.Unlock()
		if err != nil {
			h.note(log, helper, "compact-failed", err.Error())
		} else {
			sizes := [2]int{}
			for i, c := range []*Context{was, now} {
				if c != nil {
					sizes[i] = c.Used
				}
			}
			h.note(log, helper, "compact", fmt.Sprint(sizes[0], " ", sizes[1]))
		}
		if x, ok := h.view(id); worked && ok && x.Running && !x.Halted && ctx.Err() == nil {
			h.Send(id, goOnText)
			h.untilWorking(id)
		}
		h.mu.Lock()
		delete(h.besides.compacting, id)
		h.mu.Unlock()
		h.changed()
		h.sendQueued(id)
		if !worked && t.Parent == "" {
			h.tellAgain(id)
		}
	}()
	return nil
}

// untilWorking gives an agent a moment to show that it has read a message.
func (h *Hub) untilWorking(id string) {
	ctx, cancel := context.WithTimeout(h.checks, 8*time.Second)
	defer cancel()
	h.until(ctx, func() bool {
		x, ok := h.view(id)
		return !ok || !x.Running || x.Status.State == status.Working || x.Status.State == status.Blocked
	})
}

func (h *Hub) compact(ctx context.Context, t store.Terminal, before result.Turn, keep string) (worked bool, err error) {
	x, _ := h.view(t.ID)
	worked = x.Running && x.Status.State == status.Working
	opened, err := h.ready(ctx, t.ID)
	if opened {
		defer h.rest(t.ID)
	}
	if err != nil {
		return worked, err
	}
	s, err := h.session(t.ID)
	if err != nil {
		return worked, err
	}
	if worked {
		if err := s.Interrupt(); err != nil {
			return worked, err
		}
		stop, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := h.until(stop, func() bool { x, _ := h.view(t.ID); return x.Status.State != status.Working })
		cancel()
		if err != nil {
			return worked, errors.New("it did not stop its work for that")
		}
		if err := s.Settle(5 * time.Second); err != nil {
			return worked, err
		}
	}
	order := "/compact"
	if t.Agent == "claude" && keep != "" {
		order += " " + keep
	}
	if err := s.Send(order); err != nil {
		return worked, err
	}
	begun, quiet := false, time.Now()
	var failed error
	err = h.until(ctx, func() bool {
		x, ok := h.view(t.ID)
		if turns, err := h.Result(t.ID); err == nil && len(turns) > 0 && turns[len(turns)-1].Compacted > before.Compacted {
			return !ok || x.Status.State != status.Working
		}
		switch {
		case !ok || !x.Running:
			failed = errors.New("the program has exited")
			return true
		case x.Status.State == status.Working:
			begun, quiet = true, time.Now()
		case time.Since(quiet) > 12*time.Second || begun && time.Since(quiet) > 4*time.Second:
			failed = errors.New("there was nothing to summarize yet")
			return true
		}
		return false
	})
	return worked, errors.Join(err, failed)
}

// SetCompactAt chooses at how many tokens an agent makes a summary by itself, 0
// for what its CLI does. It holds from the next start on.
func (h *Hub) SetCompactAt(id string, at int) error {
	t, err := h.terminal(id)
	if err != nil {
		return err
	}
	if !h.agents.CanCompactAt(t.Agent) {
		return fmt.Errorf("%s decides by itself when it makes a summary", h.agents.Get(t.Agent).Name)
	}
	if at != 0 && (at < minCompactAt || at > 2_000_000) {
		return fmt.Errorf("choose at least %d tokens", minCompactAt)
	}
	return h.setUp(id, func(t *store.Terminal) { t.CompactAt = at })
}

// SetEffort chooses how much an agent thinks, empty for what its CLI does. It
// holds from the next start on as well.
func (h *Hub) SetEffort(id, effort string) error {
	t, err := h.terminal(id)
	if err != nil {
		return err
	}
	if all := h.agents.Efforts(t.Agent); effort != "" && !slices.Contains(all, effort) {
		if len(all) == 0 {
			return fmt.Errorf("how much %s thinks cannot be chosen here", h.agents.Get(t.Agent).Name)
		}
		return errors.New("choose one of " + strings.Join(all, ", "))
	}
	return h.setUp(id, func(t *store.Terminal) { t.Effort = effort })
}

// setUp changes how an agent is started. One that rests is ended for that, and
// the next message starts it again.
func (h *Hub) setUp(id string, change func(*store.Terminal)) error {
	if err := h.editTerminal(id, change); err != nil {
		return err
	}
	t, err := h.terminal(id)
	if err != nil {
		return err
	}
	x, _ := h.view(id)
	if x.Running && x.Status.State != status.Working && x.Status.State != status.Blocked && !h.isActive(id) && !h.occupied(id) && h.canContinue(t) == nil {
		h.stopSessions([]string{id}) // the next message starts it with that
	}
	h.changed()
	return nil
}
