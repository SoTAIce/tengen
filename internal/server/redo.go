package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// The user can have one helper do a piece of its work again, while all others
// go on. Its copy and its conversation are then as when it began with that, and
// what its lead has taken over from it since is taken out of the files of the
// lead. The earlier result is put on the shelf of the helper, and can come back.

const againMark = "-again/" // a folder of names

var (
	errLeadWorks = errors.New("the lead is at work with its files, stop the lead first")
	errLeadAsks  = errors.New("the lead waits for an answer first")
	errOwnCrew   = errors.New("its own helpers have done more since then, have it begin from its first task")
	errUnknown   = errors.New("it is not known how things were when this began")
)

// RedoTo says what a helper has to do again.
type RedoTo struct {
	Turn string `json:"turn"` // the request; the latest one if empty
	Back bool   `json:"back"` // instead of that, bring back what was put away
	Note string `json:"note"` // what the user adds to the request
	Stop bool   `json:"stop"` // the lead, if it is at work with the files that change
}

// RedoView tells before that what would happen.
type RedoView struct {
	Ask     string   `json:"ask"`
	Turns   int      `json:"turns"` // are put away
	Files   int      `json:"files"` // of its copy would change
	Working bool     `json:"working"`
	Merged  bool     `json:"merged"`           // the lead has the files of it that are put away
	Over    []string `json:"over,omitempty"`   // because of these it has to keep them
	Lead    bool     `json:"lead"`             // the lead has to be stopped first
	Applied bool     `json:"applied"`          // and the project has them too
	Others  []string `json:"others,omitempty"` // helpers that began with them
	Crew    []string `json:"crew,omitempty"`   // its own helpers, which are put away as well
}

// redo is what there is to do for that.
type redo struct {
	t, lead store.Terminal
	copied  store.Workspace
	home    store.Workspace // of the lead
	known   history
	turn    int // the first one to be put away
	fork    string
	request string
	mark    *Mark
	since   time.Time
	took    []store.Took // since then, the latest first
	again   string       // see shelf
	later   bool         // it has got other work after this
	crew    []store.Terminal
	view    RedoView
}

// hasCopy tells whether a helper works in files of its own.
func (h *Hub) hasCopy(t store.Terminal) bool {
	w, _, err := h.workspace(t.WorkspaceID)
	return err == nil && t.Parent != "" && w.Parent != ""
}

// Pieces lists what a helper has done, with what of it can be done again.
func (h *Hub) Pieces(id string) (any, error) {
	turns, err := h.Result(id)
	t, e := h.terminal(id)
	if err != nil || e != nil || !h.hasCopy(t) {
		return turns, err
	}
	out, known := make([]ChatTurn, len(turns)), h.marks.of(t.WorkspaceID)
	for i, x := range turns {
		out[i] = ChatTurn{Turn: x, Agent: t.Agent, Terminal: t.ID}
		if m := known.markOf(t.ID, turns, i); m != nil && len(m.Places) > 0 {
			out[i].Back = "files"
		}
	}
	return out, nil
}

func (h *Hub) findRedo(id string, to RedoTo) (*redo, error) {
	t, err := h.terminal(id)
	if err != nil {
		return nil, err
	}
	r := &redo{t: t}
	if r.lead, err = h.terminal(t.Parent); err != nil || !isLead(r.lead) || !h.hasCopy(t) {
		return nil, errors.New("this agent is nobody's helper")
	}
	if r.lead.Parent != "" && !h.isActive(r.lead.ID) {
		return nil, errors.New("the one it works for has handed over already, have that one do its part again")
	}
	if r.copied, _, err = h.workspace(t.WorkspaceID); err != nil {
		return nil, err
	}
	if r.home, _, err = h.workspace(r.copied.Parent); err != nil {
		return nil, err
	}
	x, _ := h.view(id)
	y, _ := h.view(r.lead.ID)
	switch {
	case x.Rewinding || y.Rewinding:
		return nil, errRewinding
	case x.Compacting || y.Compacting:
		return nil, errCompacting
	case x.Asking != nil:
		return nil, errors.New("it still answers a question beside its work")
	}
	r.view.Working = h.isActive(id)
	r.known = h.marks.of(r.copied.ID)
	turns, err := h.Result(id)
	if err != nil {
		return nil, err
	}
	if to.Back {
		err = h.findEarlier(r, turns)
	} else {
		err = h.findPiece(r, turns, to.Turn)
	}
	if err != nil {
		return nil, err
	}
	for _, c := range h.crewOf(id) {
		if c.CreatedAt.After(r.since) {
			r.crew = append(r.crew, c)
			r.view.Crew = append(r.view.Crew, c.Name)
			continue
		}
		done, err := h.Result(c.ID)
		if err != nil {
			return nil, err
		}
		if n := len(done); h.isActive(c.ID) || n > 0 && done[n-1].Start.After(r.since) {
			return nil, errOwnCrew
		}
	}
	if err := h.findTaken(r, to.Back); err != nil {
		return nil, err
	}
	if r.view.Merged && len(r.view.Over) == 0 {
		h.crew.mu.Lock()
		waits := h.crew.reading[r.lead.ID] > 0
		h.crew.mu.Unlock()
		switch {
		case !y.Running || waits:
		case y.Status.State == status.Blocked && y.Status.Kind != "plan":
			return nil, errLeadAsks
		case y.Status.State == status.Working && r.lead.Parent != "":
			return nil, errors.New("the one it works for is at work with its files, wait until it rests")
		case y.Status.State == status.Working:
			r.view.Lead = true
		}
	}
	return r, nil
}

func (h *Hub) findPiece(r *redo, turns []result.Turn, turn string) error {
	i := slices.IndexFunc(turns, func(x result.Turn) bool { return x.ID == turn })
	if turn == "" {
		for i = len(turns) - 1; i > 0 && r.known.markOf(r.t.ID, turns, i) == nil; {
			i--
		}
	}
	if i < 0 && (turn != "" || len(r.known.Marks) == 0) {
		return errors.New("this message is not in the conversation any more")
	}
	if i < 0 { // it has ended before it could begin
		i, r.mark, r.view.Ask = 0, r.known.Marks[0], r.t.Prompt
	} else {
		r.mark, r.view.Ask, r.view.Turns = r.known.markOf(r.t.ID, turns, i), turns[i].Ask, len(turns)-i
	}
	if r.mark == nil || r.mark.Places[r.copied.ID].Commit == "" {
		return errUnknown
	}
	r.turn, r.since, r.request = i, r.mark.At, r.t.Prompt
	for j := i + 1; j < len(turns); j++ {
		r.later = r.later || r.known.markOf(r.t.ID, turns, j) != nil
	}
	if i > 0 {
		all, err := h.readTurns(r.t) // with what was added to the request
		if err != nil {
			return err
		}
		at := slices.IndexFunc(all, func(x result.Turn) bool { return x.ID == turns[i].ID })
		if at < 0 {
			return errUnknown
		}
		r.fork, r.request = turns[i].ID, all[at].Ask
	}
	return nil
}

func (h *Hub) findEarlier(r *redo, turns []result.Turn) error {
	s := r.known.Shelf
	if s == nil || len(s.Terminals) != 1 {
		return errors.New("there is nothing to bring back")
	}
	r.since = s.At
	old, err := h.raw(s.Terminals[0], r.known)
	if err != nil {
		return err
	}
	if len(old) == 0 {
		return errors.New("the earlier conversation is not there any more")
	}
	for _, x := range turns {
		if !slices.ContainsFunc(old, func(y result.Turn) bool { return y.ID == x.ID && y.Start.Equal(x.Start) }) {
			r.view.Turns++
		}
	}
	return nil
}

// findTaken looks what the lead has taken over since, and whether its files can
// be without that.
func (h *Hub) findTaken(r *redo, back bool) error {
	for _, x := range slices.Backward(r.copied.Took) {
		if x.At.Before(r.since) {
			break
		}
		if x.After == "" {
			x.After = gitx.MergeOf(r.home.Path, x.Before, x.Head)
		}
		r.took = append(r.took, x)
	}
	if back {
		r.took, r.again = append(r.took, r.known.Shelf.Took...), r.known.Shelf.Again
	}
	if len(r.took) == 0 && r.again == "" {
		return nil
	}
	r.view.Merged = true
	first := r.since
	if n := len(r.took); n > 0 {
		first = r.took[n-1].At
	}
	r.view.Applied = slices.ContainsFunc(r.home.Applied, func(a store.Applied) bool { return a.At.After(first) })
	for _, o := range h.crewOf(h.top(r.lead).ID) {
		w, _, err := h.workspace(o.WorkspaceID)
		if err != nil || o.ID == r.t.ID || slices.ContainsFunc(r.crew, func(c store.Terminal) bool { return c.ID == o.ID }) {
			continue
		}
		if slices.ContainsFunc(r.took, func(x store.Took) bool {
			return x.After != "" && w.From != "" && gitx.Contains(w.Path, w.From, x.After)
		}) {
			r.view.Others = append(r.view.Others, o.Name)
		}
	}
	if left, err := gitx.Unresolved(r.home.Path); err != nil || len(left) > 0 {
		return errors.Join(err, fmt.Errorf("the lead has to resolve the conflict markers in %s first", strings.Join(left, ", ")))
	}
	now, err := gitx.Present(r.home.Path)
	if err != nil {
		return err
	}
	_, _, r.view.Over, err = h.leadFiles(r, now)
	if err == nil && back && len(r.view.Over) > 0 {
		err = sameChanged(r.view.Over)
	}
	return err
}

func sameChanged(files []string) error {
	return fmt.Errorf("the same places were changed since then: %s", strings.Join(files, ", "))
}

// leadFiles returns what the lead has without what it took over from the helper,
// and what it has once the earlier result is there again. If that cannot be, it
// names the files that are in the way.
func (h *Hub) leadFiles(r *redo, on string) (without, then string, conflicts []string, err error) {
	var changes [][2]string
	for _, x := range r.took {
		if x.After == "" { // the lead had resolved conflicts in a way that we do not find
			files, err := gitx.Changed(r.home.Path, x.Before, x.Head)
			return "", "", files, err
		}
		changes = append(changes, [2]string{x.Before, x.After})
	}
	h.repoMu.Lock()
	defer h.repoMu.Unlock()
	without = on
	if len(changes) > 0 {
		without, conflicts, err = gitx.TakeOut(r.home.Path, on, changes, "Without a result of "+r.t.Name)
	}
	if then = without; err != nil || len(conflicts) > 0 || r.again == "" {
		return
	}
	then, conflicts, err = gitx.TakeOut(r.home.Path, without, [][2]string{{r.again, r.again + "^"}}, "With an earlier result of "+r.t.Name)
	return
}

// CanRedo tells what it would mean to have a helper do something again.
func (h *Hub) CanRedo(id string, to RedoTo) (RedoView, error) {
	r, err := h.findRedo(id, to)
	if err != nil {
		return RedoView{}, err
	}
	commit := ""
	if to.Back {
		commit = r.known.Shelf.Places[r.copied.ID].Commit
	} else {
		commit = r.mark.Places[r.copied.ID].Commit
	}
	files, err := gitx.Unlike(r.copied.Path, commit)
	r.view.Files = len(files)
	return r.view, err
}

// Redo has a helper do something again, or brings back what it had done before.
func (h *Hub) Redo(id string, to RedoTo) error {
	to.Note = strings.TrimSpace(to.Note)
	h.chatMu.Lock()
	defer h.chatMu.Unlock()
	r, err := h.findRedo(id, to)
	if err != nil {
		return err
	}
	if r.view.Lead && !to.Stop {
		return errLeadWorks
	}
	defer h.changed()
	if r.view.Lead {
		h.halt([]store.Terminal{r.lead})
	}
	// It counts as at work from here on, so that its lead goes on waiting.
	ids := []string{id}
	for _, c := range r.crew {
		ids = append(ids, c.ID)
	}
	if err := h.withdraw(ids); err != nil {
		return err
	}
	for _, c := range r.crew {
		h.release(c.ID)
	}
	worked := h.isActive(id)
	if !worked {
		if err := h.claim(r.lead, id); err != nil {
			return err
		}
	}
	over := h.rewinds([]store.Terminal{r.t, r.lead})
	err = h.putAside(r, to)
	over()
	if err != nil {
		h.release(id)
		if worked {
			h.tell(r.lead.ID, "The user has stopped helper "+label(r.t)+". Its files are as it left them. Let it go on with message, or give the part to another one.")
		}
		return err
	}
	if to.Back {
		h.note(r.lead.ID, id, "redo-undone", "")
		h.newsOf(r, h.backNews(r))
		h.release(id)
		return nil
	}
	err = h.beginPiece(r, to.Note)
	h.note(r.lead.ID, id, "redo", to.Note)
	if err != nil {
		h.newsOf(r, "The user wanted helper "+label(r.t)+" to do its part again, but it could not start: "+err.Error())
		h.release(id)
		return err
	}
	h.newsOf(r, redoNews(r, to.Note))
	return nil
}

// withdraw stops helpers so that nobody is told how it ended. Who was at work
// still counts as that.
func (h *Hub) withdraw(ids []string) error {
	c := h.crew
	c.mu.Lock()
	for _, id := range ids {
		if c.active[id] {
			c.redoing[id] = true
		}
	}
	c.mu.Unlock()
	h.stopSessions(ids)
	ctx, cancel := context.WithTimeout(h.checks, 20*time.Second)
	defer cancel()
	err := h.until(ctx, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return !slices.ContainsFunc(ids, func(id string) bool { return c.redoing[id] && c.active[id] })
	})
	c.mu.Lock()
	for _, id := range ids { // it may have answered just before
		delete(c.redoing, id)
	}
	c.mu.Unlock()
	return err
}

// putAside changes the files of the lead, the copy of the helper and what is
// known of it, or nothing at all.
func (h *Hub) putAside(r *redo, to RedoTo) (err error) {
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	id := r.copied.ID
	if r.t, err = h.terminal(r.t.ID); err != nil {
		return err
	}
	r.t = h.pinned(r.t)
	merged := len(r.copied.Took)
	if r.copied, _, err = h.workspace(id); err != nil {
		return err
	}
	if r.home, _, err = h.workspace(r.home.ID); err != nil {
		return err
	}
	if len(r.copied.Took) != merged { // the lead was faster
		r.took, r.view.Others = nil, nil
		if err := h.findTaken(r, to.Back); err != nil {
			return err
		}
	}
	old := r.known.Shelf
	s := &shelf{ID: store.NewID(), Turns: r.view.Turns, Marks: r.known.Marks, Terminals: []store.Terminal{r.t}, Crew: slices.Clone(r.crew)}
	for _, c := range r.crew {
		w, _, err := h.workspace(c.WorkspaceID)
		if err != nil {
			return err
		}
		s.Copies = append(s.Copies, w)
	}
	for i, c := range s.Crew {
		s.Crew[i] = h.pinned(c)
	}
	before, err := h.spentIn(append([]store.Terminal{r.t}, r.crew...), r.known)
	if err != nil {
		return err
	}

	// All that can fail without a trace comes first.
	next := r.t
	then := place{}
	if to.Back {
		next, then = old.Terminals[0], old.Places[id]
		next.Parent, next.Log = r.t.Parent, r.t.Log
	} else {
		then = r.mark.Places[id]
		if next, err = h.earlier(r); err != nil {
			return err
		}
	}
	places, done := map[string]place{}, false
	defer func() {
		if !done {
			h.dropMark(s.ID, places)
			gitx.DropMarks(r.copied.Path, id+"/"+s.ID+againMark)
			if r.fork != "" && next.Agent == "claude" && !to.Back {
				result.Forget(next.SessionID)
			}
		}
	}()
	for _, w := range []store.Workspace{r.copied, r.home} {
		if places[w.ID], err = h.markPlace(w, s.ID, 2*time.Minute); err != nil {
			return err
		}
	}
	s.Places = map[string]place{id: places[id]}
	after, err := h.spentIn([]store.Terminal{next}, r.known)
	if err != nil {
		return err
	}
	s.Spent = without(before, after)
	history := history{Marks: r.known.Marks, Shelf: s, Spent: r.known.Spent}
	if to.Back {
		history.Marks = old.Marks
	} else {
		history.Marks = nil
		for _, m := range r.known.Marks {
			if m.At.Before(r.mark.At) {
				history.Marks = append(history.Marks, m)
			}
		}
		if old != nil {
			history.Spent = append(slices.Clip(history.Spent), old.Spent...) // it cannot come back any more
		}
	}

	if err := h.marks.begin(id, going{s.ID, places, history}); err != nil {
		return err
	}
	defer h.marks.end(id)
	err = h.swapFiles(r, to, s, then)
	if err == nil {
		s.At = time.Now()
		err = h.store.Update(func(d *store.Data) error {
			for _, w := range s.Copies {
				dropWorkspace(d, w.ID)
			}
			if to.Back {
				for _, w := range old.Copies {
					d.Workspaces = append(d.Workspaces, &w)
				}
				for _, t := range old.Crew {
					t.Owes = false
					d.Terminals = append(d.Terminals, &t)
				}
			}
			at := slices.IndexFunc(d.Terminals, func(t *store.Terminal) bool { return t.ID == next.ID })
			if at < 0 {
				return errNotFound
			}
			next.Owes = !to.Back
			d.Terminals[at] = &next
			for _, w := range d.Workspaces {
				if w.ID == id {
					w.Rewound, w.Back = &store.Rewound{At: s.At, Turns: s.Turns, Files: true, Again: !to.Back}, s.ID
				}
				if w.ID == id || w.ID == r.home.ID {
					w.Check = nil
				}
			}
			return nil
		})
	}
	if err != nil {
		return errors.Join(err, h.turnBackNow(places, nil))
	}
	done = true
	was := r.t
	r.t = next
	h.crew.mu.Lock()
	h.setNews(next.ID, nil)
	h.crew.mu.Unlock()
	h.settle(id, history, old, s.ID, places)
	h.freshen([]store.Terminal{was, next})
	return nil
}

// earlier is the helper as it was when it began with a piece, but for its
// conversation, which is a new one or a copy of that until there.
func (h *Hub) earlier(r *redo) (store.Terminal, error) {
	t, m := r.t, r.mark.Lead
	t.Model, t.Why = m.Model, m.Why
	t.Plan, t.PlanAt, t.PlanState, t.PlanNote, t.PlanReply, t.Parts, t.Proposal = m.Plan, m.PlanAt, m.PlanState, m.PlanNote, m.PlanReply, m.Parts, m.Proposal
	t.Brief, t.BriefAt, t.DoneWhen, t.Record, t.RecordAt, t.Seen = m.Brief, m.BriefAt, m.DoneWhen, m.Record, m.RecordAt, m.Seen
	t.Log = upTo(t.Log, r.since, func(e store.Event) time.Time { return e.At })
	t.Asides = upTo(t.Asides, r.since, func(a store.Aside) time.Time { return a.At })
	t.News, t.Queued = nil, nil
	if r.turn == 0 {
		t.StartedAt, t.SessionID, t.Until, t.Forks = time.Now(), "", "", nil
		if h.agents.PicksSession(t.Agent) {
			t.SessionID = agent.NewSession()
		}
		return t, nil
	}
	ctx, cancel := context.WithTimeout(h.checks, 2*time.Minute)
	defer cancel()
	t, err := h.forkBefore(ctx, t, r.fork)
	if err != nil {
		return t, errFork{h.agents.Get(t.Agent).Name, err}
	}
	return t, nil
}

// swapFiles brings the copy of a helper to where it was, and takes what is put
// away out of the files of its lead.
func (h *Hub) swapFiles(r *redo, to RedoTo, s *shelf, then place) error {
	id := r.copied.ID
	if err := h.turnBackNow(map[string]place{id: then}, nil); err != nil {
		return err
	}
	if len(r.took) == 0 && r.again == "" {
		return nil
	}
	if err := gitx.Save(r.home.Path); err != nil {
		return err
	}
	head, err := gitx.Head(r.home.Path)
	if err != nil {
		return err
	}
	without, next, left, err := h.leadFiles(r, head)
	switch r.view.Over = left; {
	case err != nil:
		return err
	case len(left) > 0 && to.Back:
		return sameChanged(left)
	case len(left) > 0: // so it goes on with what the lead has now
		if err := gitx.Reset(r.copied.Path, r.home.Branch); err != nil {
			return err
		}
		return h.editWorkspace(id, func(w *store.Workspace) {
			w.From, w.Merged, w.Took = head, r.copied.Merged, r.copied.Took
		})
	}
	if without != head {
		if s.Again, err = gitx.Again(r.home.Path, without, head, "With a result of "+r.t.Name); err != nil {
			return err
		}
		if err := gitx.Keep(r.home.Path, id+"/"+s.ID+againMark+"then", s.Again); err != nil {
			return err
		}
	}
	if next != without {
		s.Took = []store.Took{{At: time.Now(), Before: without, After: next}}
		if err := gitx.Keep(r.home.Path, id+"/"+s.ID+againMark+"now", next); err != nil {
			return err
		}
	}
	if next == head {
		return nil
	}
	return gitx.Advance(r.home.Path, next)
}

// beginPiece gives a helper its request once more.
func (h *Hub) beginPiece(r *redo, note string) error {
	said := h.saidMeanwhile(r)
	h.markPiece(r.t)
	h.marks.edit(r.copied.ID, func(x *history) {
		if n := len(x.Marks); n > 0 && len(said)+len(note) > 0 {
			m := *x.Marks[n-1]
			if m.Said = said; note != "" {
				m.Said = append(slices.Clone(said), note)
			}
			x.Marks = append(slices.Clone(x.Marks[:n-1]), &m)
		}
	})
	text := agent.DoAgain(r.request, note, said, len(r.view.Over) > 0)
	if lead, err := h.terminal(r.lead.ID); err == nil && r.turn > 0 {
		text += h.changedBrief(lead, r.t, r.since)
	}
	if r.turn == 0 {
		t := r.t
		t.Prompt = text
		h.startMu.Lock()
		err := h.relaunch(t, false)
		h.startMu.Unlock()
		if err != nil {
			return err
		}
	} else if err := h.Send(r.t.ID, text); err != nil {
		return err
	}
	go h.watch(r.lead.ID, r.t, r.turn)
	return nil
}

// saidMeanwhile is what others said to a helper while it did what it does again
// now. It has forgotten that.
func (h *Hub) saidMeanwhile(r *redo) (out []string) {
	out = slices.Clone(r.mark.Said)
	lead, err := h.terminal(r.lead.ID)
	if err != nil {
		return
	}
	ask, begun := "", false
	for _, e := range lead.Log {
		if e.Helper != r.t.ID || !e.At.After(r.since) {
			continue
		}
		switch e.Kind {
		case "start", "more", "you-more", "redo": // noted right after it has begun
			if begun {
				return
			}
			begun = true
		case "ask":
			ask = e.Text
		case "reply", "you-reply":
			out = append(out, strings.TrimSpace(ask+" → "+e.Text))
		case "tell", "you":
			out = append(out, e.Text)
		}
	}
	return
}

// newsOf tells a lead what the user has done with a helper, in place of what it
// has not read yet about that one.
func (h *Hub) newsOf(r *redo, text string) {
	c := h.crew
	c.mu.Lock()
	news := slices.DeleteFunc(slices.Clone(c.news[r.lead.ID]), func(s string) bool {
		first, _, _ := strings.Cut(s, "\n")
		return strings.Contains(first, "elper "+label(r.t))
	})
	h.setNews(r.lead.ID, news)
	c.starts[r.lead.ID] = true
	c.mu.Unlock()
	h.tell(r.lead.ID, text)
}

func redoNews(r *redo, note string) string {
	s := "The user has helper " + label(r.t) + " do its part again from its beginning"
	if r.turn > 0 {
		s = "The user has helper " + label(r.t) + " do again what it was asked with: " + shorten(strings.Join(strings.Fields(agent.WithoutNote(r.request)), " "), 200)
	}
	if note != "" {
		s += "\nThe user says about that: " + note + "\n"
	} else {
		s += ". "
	}
	s += "What it answered to that before does not count any more."
	if r.later {
		s += " Work that it got later is put away as well: give it that again if it is still needed."
	}
	switch {
	case len(r.view.Over) > 0:
		s += " The files that you had merged from it stay in your folder, because the same places were changed since (" + strings.Join(r.view.Over, ", ") + "). It changes them on top of what you have now."
	case r.view.Merged:
		s += " The files that you had merged from it for this are out of your folder again."
	}
	if len(r.view.Others) > 0 {
		s += " These helpers began with its earlier files, so check whether their work still fits: " + strings.Join(r.view.Others, ", ") + "."
	}
	return s + "\nCall wait for its new answer and merge it. Then check what builds on it, and correct what you have told the user if that changes."
}

func (h *Hub) backNews(r *redo) string {
	s := "The user has brought back the earlier result of helper " + label(r.t) + ". It counts again, and what the helper did since then does not. Read what it had handed over with brief and its id."
	w, _, err := h.workspace(r.copied.ID)
	switch {
	case err == nil && r.known.Shelf.Again != "":
		s += " Its files are in your folder again."
	case err == nil && len(h.unmerged(r.t)) > 0:
		s += " Its files are as they were then. You do not have all of them: merge it."
	case err == nil && w.Merged != "":
		s += " Its files are as they were then."
	}
	return s + "\nCheck what builds on it, and correct what you have told the user if that changes."
}
