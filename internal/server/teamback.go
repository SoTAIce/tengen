package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"tengen/internal/agent"
	"tengen/internal/result"
	"tengen/internal/store"
)

// When a conversation with helpers goes back, all of them go back with it. Whoever
// had handed over by then keeps that. Whoever was at work begins that piece again,
// because its files and its conversation do not fit together in the middle. Whoever
// came later is put on the shelf. Besides the messages of the user there are moments
// to go back to: when a helper had handed over, and when the lead had its files.
// The lead was in the middle of a request then. It goes back to the beginning of
// that, gets it once more and is told what the team has done until the moment.

var (
	errTeamUnknown = errors.New("it is not known how the team was at that time")
	errGone        = errors.New("this message is not in the conversation any more")
)

const wentBack = "the user went back to an earlier moment"

// step is how one helper goes back.
type step struct {
	t store.Terminal // as it will be
	m *member        // nil if it comes from the shelf as it is
}

// lent is a helper that is only on a shelf now.
type lent struct {
	t store.Terminal
	w store.Workspace
}

// lendable lists the helpers that were put away when others did a piece again.
func (h *Hub) lendable(live []store.Terminal) map[string]lent {
	out := map[string]lent{}
	seen := map[string]bool{}
	var look func(workspaceID string)
	look = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		s := h.marks.of(id).Shelf
		if s == nil {
			return
		}
		for _, w := range s.Copies {
			for _, t := range s.Crew {
				if _, ok := out[t.ID]; t.WorkspaceID == w.ID && !ok {
					out[t.ID] = lent{t, w}
				}
			}
			look(w.ID)
		}
	}
	for _, t := range live {
		if h.hasCopy(t) {
			look(t.WorkspaceID)
		}
	}
	return out
}

// crewBack finds what every helper goes back to.
func (h *Hub) crewBack(w *way, mark *Mark) error {
	if len(w.live) == 0 && (mark == nil || len(mark.Crew) == 0) {
		return nil
	}
	if mark == nil || w.places == nil {
		return errTeamUnknown
	}
	lead := w.next[len(w.next)-1].ID
	known, pool := map[string]time.Time{}, h.lendable(w.live) // since when each is as it will be
	leads := func(id string) bool {
		return slices.ContainsFunc(w.now, func(t store.Terminal) bool { return t.ID == id })
	}
	for i := range mark.Crew {
		m := &mark.Crew[i]
		id, direct := m.Helper.ID, leads(m.Helper.Parent)
		at := slices.IndexFunc(w.live, func(t store.Terminal) bool { return t.ID == id })
		if known[m.Helper.Parent].IsZero() && !direct {
			delete(w.places, m.Helper.WorkspaceID)
			continue
		}
		var t store.Terminal
		if at >= 0 {
			t = w.live[at]
		} else if x, ok := pool[id]; ok {
			t = x.t
			w.lent = append(w.lent, x)
		} else if direct {
			return errTeamUnknown
		} else { // it was put away with a result that cannot come back any more
			delete(w.places, m.Helper.WorkspaceID)
			continue
		}
		since := mark.At
		if m.Works {
			since = m.Since
		}
		known[id] = since
		t = asIn(t, m.Helper, since)
		t.News, t.Owes, t.Parent = m.News, m.Works, m.Helper.Parent
		if direct {
			t.Parent = lead
		}
		w.crew = append(w.crew, step{t, m})
		if !m.Works {
			w.view.Keep = append(w.view.Keep, t.Name)
			continue
		}
		w.view.Again = append(w.view.Again, t.Name)
		if at < 0 {
			continue
		}
		if turns, err := h.present(asFar(t, m)); err == nil {
			if n := after(turns, m.After); n >= 0 && n < len(turns) && turns[n].Tokens != nil {
				w.view.Spend += turns[n].Tokens.In + turns[n].Tokens.Out
			}
		}
	}
	for _, t := range w.live {
		if !known[t.ID].IsZero() {
			continue
		}
		since := known[t.Parent]
		if leads(t.Parent) {
			since = mark.At
		}
		if t.CreatedAt.Before(since) {
			return errTeamUnknown
		}
		w.away = append(w.away, t)
		w.view.Away = append(w.view.Away, t.Name)
	}
	return nil
}

// crewForth finds how the helpers on the shelf come back.
func (h *Hub) crewForth(w *way, s *shelf) {
	for _, t := range s.Crew {
		if !slices.ContainsFunc(w.live, func(x store.Terminal) bool { return x.ID == t.ID }) {
			x := lent{t: t}
			if at := slices.IndexFunc(s.Copies, func(c store.Workspace) bool { return c.ID == t.WorkspaceID }); at >= 0 {
				x.w = s.Copies[at]
			}
			w.lent = append(w.lent, x)
			w.view.Return = append(w.view.Return, t.Name)
		}
		w.crew = append(w.crew, step{t, nil})
	}
	for _, t := range w.live {
		if !slices.ContainsFunc(s.Crew, func(x store.Terminal) bool { return x.ID == t.ID }) {
			w.away = append(w.away, t)
			w.view.Away = append(w.view.Away, t.Name)
		}
	}
	for _, t := range slices.Concat(s.Terminals, s.Crew) {
		w.view.Rests = w.view.Rests || t.Owes
	}
}

// asIn is an agent as it was at some moment, but for its conversation.
func asIn(t, then store.Terminal, since time.Time) store.Terminal {
	t.Model, t.Why = then.Model, then.Why
	t.Plan, t.PlanAt, t.PlanState, t.PlanNote, t.PlanReply, t.Parts, t.Proposal = then.Plan, then.PlanAt, then.PlanState, then.PlanNote, then.PlanReply, then.Parts, then.Proposal
	t.Brief, t.BriefAt, t.DoneWhen, t.Record, t.RecordTitle, t.RecordAt, t.Seen = then.Brief, then.BriefAt, then.DoneWhen, then.Record, then.RecordTitle, then.RecordAt, then.Seen
	t.Log = upTo(t.Log, since, func(e store.Event) time.Time { return e.At })
	t.Asides = upTo(t.Asides, since, func(a store.Aside) time.Time { return a.At })
	t.News, t.Queued = nil, nil
	return t
}

// asFar is a helper with the conversation that it had at a moment.
func asFar(t store.Terminal, m *member) store.Terminal {
	if m.After != "" {
		t.SessionID, t.StartedAt, t.Until, t.Forks = m.Helper.SessionID, m.Helper.StartedAt, m.Helper.Until, m.Helper.Forks
	}
	return t
}

// after finds the place behind a request, or -1.
func after(turns []result.Turn, id string) int {
	if id == "" {
		return 0
	}
	n := slices.IndexFunc(turns, func(x result.Turn) bool { return x.ID == id })
	if n < 0 {
		return -1
	}
	return n + 1
}

// anew is an agent whose conversation is about to begin.
func (h *Hub) anew(t store.Terminal) store.Terminal {
	t.StartedAt, t.SessionID, t.Until, t.Forks = time.Now(), "", "", nil
	if h.agents.PicksSession(t.Agent) {
		t.SessionID = agent.NewSession()
	}
	return t
}

// talkThen gives a helper its conversation as it was. made is one that nobody
// needs if the rest fails.
func (h *Hub) talkThen(t store.Terminal, m *member) (next store.Terminal, made string, err error) {
	if m.After == "" {
		if turns, err := h.present(t); err != nil || len(turns) == 0 && !m.Works {
			return t, "", err
		}
		return h.anew(t), "", nil
	}
	t = asFar(t, m)
	turns, err := h.present(t)
	if err != nil {
		return t, "", err
	}
	n := after(turns, m.After)
	if n < 0 {
		return t, "", fmt.Errorf("the conversation of %s is not there any more", t.Name)
	}
	if n == len(turns) {
		return t, "", nil
	}
	ctx, cancel := context.WithTimeout(h.checks, 2*time.Minute)
	defer cancel()
	if next, err = h.forkBefore(ctx, t, turns[n].ID); err != nil {
		return t, "", fmt.Errorf("the conversation of %s could not go back: %w", t.Name, err)
	}
	if next.Agent == "claude" {
		made = next.SessionID
	}
	return next, made, nil
}

// asShelved is talkThen for one that comes back from a shelf.
func (h *Hub) asShelved(t store.Terminal, s *shelf) (store.Terminal, string, error) {
	end, ok := s.Ends[t.ID]
	if !ok || t.Fresh {
		return t, "", nil
	}
	return h.talkThen(t, &member{Helper: t, After: end})
}

// noteEnds remembers how far the conversations on a shelf go.
func (h *Hub) noteEnds(s *shelf) error {
	s.Ends = map[string]string{}
	for _, t := range slices.Concat(s.Terminals, s.Crew) {
		if !result.Supported(t.Agent) {
			continue
		}
		turns, err := h.present(t)
		if err != nil {
			return err
		}
		s.Ends[t.ID] = ""
		if n := len(turns); n > 0 {
			s.Ends[t.ID] = turns[n-1].ID
		}
	}
	return nil
}

// spentOf lists all requests in the transcripts of agents, each with what is
// known of its own copy.
func (h *Hub) spentOf(home history, all ...store.Terminal) (out []spentTurn, err error) {
	for _, t := range all {
		if h.hasCopy(t) {
			home = h.marks.of(t.WorkspaceID)
		}
		x, err := h.spentIn([]store.Terminal{t}, home)
		if err != nil {
			return nil, err
		}
		out = append(out, x...)
	}
	return
}

func (x history) putAway() []spentTurn {
	if x.Shelf == nil {
		return x.Spent
	}
	return slices.Concat(x.Spent, x.Shelf.Spent)
}

// until is what was known of a helper at a moment.
func (x history) until(at time.Time) history {
	marks := x.Marks
	if x.Shelf != nil {
		marks = slices.Concat(x.Shelf.Marks, x.Marks)
	}
	seen, out := map[string]bool{}, history{}
	for _, m := range marks {
		if m.At.Before(at) && !seen[m.ID] {
			seen[m.ID] = true
			out.Marks = append(out.Marks, m)
		}
	}
	slices.SortStableFunc(out.Marks, func(a, b *Mark) int { return a.At.Compare(b.At) })
	if x.Shelf != nil && x.Shelf.At.Before(at) {
		out.Shelf = x.Shelf
	}
	return out
}

// recall stops all helpers of a conversation, so that nobody is told how it
// ended, and returns who was at work.
func (h *Hub) recall(id string) (busy []store.Terminal, err error) {
	h.teamMu.Lock() // what a lead had begun to do gets done
	live := h.crewIn(id)
	h.teamMu.Unlock()
	var ids []string
	for _, t := range live {
		if ids = append(ids, t.ID); h.isActive(t.ID) {
			busy = append(busy, t)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	err = h.withdraw(ids)
	for _, t := range busy {
		h.release(t.ID)
		// It may not have said anything yet, and can be told to go on later.
		if t, e := h.terminal(t.ID); e == nil && t.SessionID == "" {
			if t = h.pinned(t); t.SessionID != "" && t.SessionID != "-" {
				h.editTerminal(t.ID, func(x *store.Terminal) { x.SessionID = t.SessionID })
			}
		}
	}
	return busy, err
}

func (h *Hub) setBack(leads []store.Terminal, on bool) {
	h.crew.mu.Lock()
	defer h.crew.mu.Unlock()
	for _, t := range leads {
		if h.crew.back[t.ID] = on; !on {
			delete(h.crew.back, t.ID)
		}
	}
}

// sorry tells the leads that their helpers were stopped for nothing.
func (h *Hub) sorry(busy []store.Terminal) {
	for _, t := range busy {
		if t, err := h.terminal(t.ID); err == nil {
			h.tell(t.Parent, stoppedNews(t))
		}
	}
}

func stoppedNews(t store.Terminal) string {
	return "The user has stopped helper " + label(t) + ". Its files are as it left them. Let it go on with message, or give the part to another one."
}

// lend brings helpers back from a shelf, so that they can be worked with.
func (h *Hub) lend(all []lent) error {
	if len(all) == 0 {
		return nil
	}
	return h.store.Update(func(d *store.Data) error {
		for _, x := range all {
			w, t := x.w, x.t
			t.Owes = false
			if w.ID != "" && store.Find(d.Workspaces, func(y *store.Workspace) bool { return y.ID == w.ID }) == nil {
				d.Workspaces = append(d.Workspaces, &w)
			}
			if store.Find(d.Terminals, func(y *store.Terminal) bool { return y.ID == t.ID }) == nil {
				d.Terminals = append(d.Terminals, &t)
			}
		}
		return nil
	})
}

func (h *Hub) unlend(ids []string) {
	if len(ids) == 0 {
		return
	}
	h.store.Update(func(d *store.Data) error {
		for _, id := range ids {
			dropHelper(d, id)
		}
		return nil
	})
}

// dropHelper takes a helper out of the store, with its copy if it has one.
func dropHelper(d *store.Data, id string) {
	t := store.Find(d.Terminals, func(t *store.Terminal) bool { return t.ID == id })
	if t == nil {
		return
	}
	if w := store.Find(d.Workspaces, func(w *store.Workspace) bool { return w.ID == t.WorkspaceID }); w != nil && w.Parent != "" {
		dropWorkspace(d, w.ID)
		return
	}
	d.Terminals = store.Remove(d.Terminals, func(t *store.Terminal) bool { return t.ID == id })
}

// crewState puts all helpers of a conversation on a shelf, as they are.
func (h *Hub) crewState(s *shelf, live, busy []store.Terminal) error {
	for _, t := range live {
		t, err := h.terminal(t.ID)
		if err != nil {
			return err
		}
		t = h.pinned(t)
		t.Queued = nil
		t.Owes = slices.ContainsFunc(busy, func(x store.Terminal) bool { return x.ID == t.ID })
		s.Crew = append(s.Crew, t)
		if w, _, err := h.workspace(t.WorkspaceID); err != nil {
			return err
		} else if w.Parent != "" {
			s.Copies = append(s.Copies, w)
		}
	}
	return nil
}

// histories tells what will be known of each copy of a helper, and puts what is
// known now on the shelf. old is the shelf that comes back, if one does.
func (h *Hub) histories(w *way, s, old *shelf, alive []spentTurn) (map[string]history, error) {
	out := map[string]history{}
	for _, x := range w.crew {
		id := x.t.WorkspaceID
		now, err := h.terminal(x.t.ID)
		if err != nil {
			return nil, err
		}
		if !h.hasCopy(now) {
			continue
		}
		was := h.marks.of(id)
		var next history
		if x.m != nil {
			at := w.mark.At
			if x.m.Works {
				at = x.m.Since
			}
			next = was.until(at)
		} else if y, ok := old.Known[id]; ok {
			next = y
		} else {
			continue
		}
		spent, err := h.spentOf(was, now)
		if err != nil {
			return nil, err
		}
		here := alive
		if next.Shelf != nil {
			here = slices.Concat(alive, next.Shelf.Spent)
		}
		next.Spent = without(slices.Concat(was.putAway(), spent), here)
		if out[id] = next; s.Known == nil {
			s.Known = map[string]history{}
		}
		s.Known[id] = was
	}
	return out, nil
}

// putCrew writes down how the helpers are now.
func putCrew(d *store.Data, w *way, old *shelf, histories map[string]history) {
	for _, t := range w.away {
		dropHelper(d, t.ID)
	}
	for _, x := range w.crew {
		if at := slices.IndexFunc(d.Terminals, func(t *store.Terminal) bool { return t.ID == x.t.ID }); at >= 0 {
			t := x.t
			d.Terminals[at] = &t
		}
	}
	for _, c := range d.Workspaces {
		next, ok := histories[c.ID]
		if !ok {
			continue
		}
		if c.Check = nil; next.Shelf == nil {
			c.Rewound = nil
		}
		if old != nil {
			if at := slices.IndexFunc(old.Copies, func(x store.Workspace) bool { return x.ID == c.ID }); at >= 0 {
				c.Rewound, c.Back = old.Copies[at].Rewound, old.Copies[at].Back
			}
		}
	}
	for _, x := range w.crew { // on the shelf nobody has gone on
		if x.m != nil || !x.t.Owes {
			continue
		}
		t := store.Find(d.Terminals, func(t *store.Terminal) bool { return t.ID == x.t.ID })
		if t.Owes = false; t.Parent != "" {
			if p := store.Find(d.Terminals, func(p *store.Terminal) bool { return p.ID == t.Parent }); p != nil {
				noteInterrupted(p, *t, wentBack)
			}
		}
	}
}

// crewNow is for what is only in memory. Who was at work counts as that again
// from here on.
func (h *Hub) crewNow(w *way) {
	c := h.crew
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range slices.Concat(w.now, w.live) {
		delete(c.news, t.ID)
		delete(c.spoken, t.ID)
		delete(c.starts, t.ID)
	}
	delete(c.had, w.home.ID)
	all := slices.Clone(w.next)
	for _, x := range w.crew {
		all = append(all, x.t)
		if x.m != nil && x.m.Works {
			c.active[x.t.ID] = true
		}
		if w.node != nil && slices.ContainsFunc(w.next, func(t store.Terminal) bool { return t.ID == x.t.Parent }) {
			c.had[w.home.ID] = append(c.had[w.home.ID], x.t.Name)
		}
	}
	for _, t := range all {
		if t, err := h.terminal(t.ID); err == nil && len(t.News) > 0 {
			c.news[t.ID] = slices.Clone(t.News)
		}
	}
}

// goOn has the team go on from where it is now.
func (h *Hub) goOn(w *way) error {
	lead, err := h.terminal(w.next[len(w.next)-1].ID)
	if err != nil {
		return err
	}
	text := ""
	if w.node != nil {
		ask := cmp.Or(w.node.Ask, wakeText)
		if w.first {
			ask = lead.Prompt
		}
		text = agent.BackAt(ask, w.node.Said, h.teamContext(lead, false))
	}
	for _, x := range w.crew {
		if x.m == nil || !x.m.Works {
			continue
		}
		if err := h.beginAnew(x); err != nil {
			h.note(x.t.Parent, x.t.ID, "failed", err.Error())
			h.tell(x.t.Parent, "Helper "+label(x.t)+" could not begin again: "+err.Error()+". Let it go on with message, or give the part to another one.", x.t.ID)
		}
	}
	switch {
	case w.node == nil:
		return nil
	case lead.Until != "":
		return h.handOver(lead, store.Message{Text: text, Agent: lead.Agent, Model: lead.Model}, lead.Planning)
	case w.first:
		lead.Prompt = text
		h.startMu.Lock()
		defer h.startMu.Unlock()
		return h.relaunch(lead, false)
	}
	return h.Send(lead.ID, text)
}

func (h *Hub) beginAnew(x step) error {
	t, err := h.terminal(x.t.ID)
	if err != nil {
		return err
	}
	lead, err := h.terminal(t.Parent)
	if err != nil {
		return err
	}
	copied, _, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return err
	}
	turns, err := h.Result(t.ID)
	if err != nil {
		return err
	}
	r := &redo{t: t, lead: lead, copied: copied, turn: len(turns), request: cmp.Or(x.m.Ask, t.Prompt), mark: &Mark{Said: x.m.Said}, since: x.m.Since}
	if err := h.beginPiece(r, ""); err != nil {
		return err
	}
	h.note(lead.ID, t.ID, "resume", "")
	return nil
}

// Moment is where a conversation can go back to: before a message, or with Mark
// right after something in a team.
type Moment struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"` // "you", "done" or "merge"
	Mark     string    `json:"mark,omitempty"`
	Terminal string    `json:"terminal,omitempty"`
	Turn     string    `json:"turn,omitempty"`
	Helper   string    `json:"helper,omitempty"`
	Text     string    `json:"text"`
}

// Moments lists them, the latest first.
func (h *Hub) Moments(id string) ([]Moment, error) {
	talk, err := h.Chat(id)
	if err != nil {
		return nil, err
	}
	out := []Moment{}
	for _, t := range talk {
		if t.Back == "files" && !strings.HasPrefix(t.Ask, "[Tengen]") {
			out = append(out, Moment{At: t.Start, Kind: "you", Terminal: t.Terminal, Turn: t.ID, Text: t.Ask})
		}
	}
	there, texts := map[string]bool{}, map[string]string{}
	for _, t := range h.talkers(id) {
		turns, err := h.present(t)
		if err != nil {
			return nil, err
		}
		there[t.ID] = true
		for _, x := range turns {
			there[t.ID+x.ID] = true
		}
		for _, e := range t.Log {
			texts[e.Mark] = e.Text
		}
	}
	for _, m := range h.marks.of(id).Marks {
		if m.Kind != "" && there[m.Terminal+m.After] {
			out = append(out, Moment{At: m.At, Kind: m.Kind, Mark: m.ID, Helper: m.Helper, Text: texts[m.ID]})
		}
	}
	slices.SortStableFunc(out, func(a, b Moment) int { return b.At.Compare(a.At) })
	return out, nil
}

// settle writes down what is known of conversations now, and lets go of what
// nothing in them needs any more. places were marked for that, called name.
func (h *Hub) settle(next map[string]history, name string, places map[string]place) {
	was, now := newHolds(), newHolds()
	was.places(name, places)
	for id, x := range next {
		was.add(id, h.marks.of(id))
		if err := h.marks.edit(id, func(y *history) { *y = x }); err != nil {
			fmt.Fprintln(os.Stderr, "tengen: it was not noted that a conversation went back:", err)
			return
		}
	}
	for id := range next { // they are all of one family
		if w, _, err := h.workspace(id); err == nil {
			now = h.family(w)
			break
		}
	}
	for at, p := range was.marks {
		if _, ok := now.marks[at]; !ok {
			h.dropMark(at[1], map[string]place{at[0]: p})
		}
	}
	needed := now.shelved()
	for id, s := range was.shelves {
		if now.shelves[id] == nil {
			h.forgetShelved(was.of[id], s, needed)
		}
	}
}

func lentIDs(all []lent) (ids []string) {
	for _, x := range all {
		ids = append(ids, x.t.ID)
	}
	return
}

func withHome(id string, next history, crew map[string]history) map[string]history {
	out := maps.Clone(crew)
	if out == nil {
		out = map[string]history{}
	}
	out[id] = next
	return out
}
