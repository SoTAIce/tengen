package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// The user can go back to before something they have said. The agent then goes
// on in a copy of its conversation that ends there, with the files of that time.
// The conversation itself and the latest files are put on a shelf, and trade
// places with the present ones when the user wants them back. If any step fails,
// all is as it was.

// BackTo says where a conversation goes back to. Without a request, what was
// put away comes back.
type BackTo struct {
	Terminal string `json:"terminal"`
	Turn     string `json:"turn"`
	Mark     string `json:"mark"`  // instead of a message, a moment in the work of a team
	Files    bool   `json:"files"` // they go back as well
	Stop     bool   `json:"stop"`  // the agent, if it is at work
	Undo     bool   `json:"undo"`  // take back what was applied since
	Text     bool   `json:"text"`  // the conversation is told to a new one, because its CLI cannot go back
}

// BackView tells what would happen.
type BackView struct {
	Ask     string `json:"ask"`
	Turns   int    `json:"turns"`             // are put away
	Files   int    `json:"files"`             // would change
	NoFiles string `json:"noFiles,omitempty"` // why they cannot go back
	Applied bool   `json:"applied"`           // something was, and has to be taken back first
	Working bool   `json:"working"`
	// Of a team, which goes back as a whole: who keeps what is there, begins its
	// piece again, is put away or comes back, and the tokens that the pieces took.
	Team   bool     `json:"team,omitempty"`
	Keep   []string `json:"keep,omitempty"`
	Again  []string `json:"again,omitempty"`
	Away   []string `json:"away,omitempty"`
	Return []string `json:"return,omitempty"`
	Spend  int      `json:"spend,omitempty"`
	Rests  bool     `json:"rests,omitempty"` // it was at work when it was put away, and will not go on by itself
}

var (
	errRewinding    = errors.New("it goes back to an earlier message, wait a moment")
	errSaySomething = errors.New("the next message begins a new conversation here, send that first")
	errStillWorks   = errors.New("the agent is still at work, stop it first")
	errApplied      = errors.New("something was applied since then, take that back first")
)

// errFork is returned if a CLI could not go back. There is another way then.
type errFork struct {
	name string
	error
}

func (e errFork) Unwrap() error { return e.error }
func (e errFork) Error() string {
	return e.name + " could not go back in its conversation: " + e.error.Error()
}

// way is what there is to do to go back.
type way struct {
	home    store.Workspace
	known   history
	now     []store.Terminal // that take part, the present one last
	next    []store.Terminal
	fork    string        // the request before which the last of next has to end
	back    []result.Turn // of that, what is put away
	places  map[string]place
	noFiles string
	marks   []*Mark
	view    BackView

	mark  *Mark
	node  *Mark            // the same, if it is a moment of a team
	first bool             // the last of next gets its first request again
	live  []store.Terminal // the helpers there are
	crew  []step
	away  []store.Terminal
	lent  []lent
	busy  []store.Terminal // helpers that were stopped for this
	works bool             // and whether the agent was
}

// raw returns what a terminal has in its transcript, with what each turn took.
func (h *Hub) raw(t store.Terminal, x history) ([]result.Turn, error) {
	turns, err := h.readTurns(t)
	if err == nil && t.Agent == "antigravity" {
		away := slices.Clone(x.Spent)
		if x.Shelf != nil {
			away = append(away, x.Shelf.Spent...)
		}
		turns = h.spreadAgy(t, turns, away)
	}
	return turns, err
}

// findWay looks how a conversation can go back, and changes nothing.
func (h *Hub) findWay(id string, to BackTo) (*way, error) {
	home, _, err := h.workspace(id)
	if err != nil {
		return nil, err
	}
	w := &way{home: home, known: h.marks.of(id), now: h.talkers(id)}
	if home.Parent != "" || home.With != "" || len(w.now) == 0 {
		return nil, errors.New("there is no conversation here")
	}
	w.live = h.crewIn(id)
	if err := h.canRest(w); err != nil {
		return nil, err
	}
	if to.forth() {
		err = h.wayForth(w)
	} else if err = h.wayBack(w, to); err == nil {
		err = h.crewBack(w, w.mark)
	}
	if err != nil {
		return nil, err
	}
	w.view.Team = len(w.live)+len(w.crew) > 0
	for _, p := range h.places(id) {
		for _, a := range p.Applied {
			if to, ok := w.places[p.ID]; ok && !hasTime(to.Applied, a.At) {
				w.view.Applied = true
			}
		}
	}
	w.view.NoFiles = w.noFiles
	return w, nil
}

func (to BackTo) forth() bool { return to.Turn == "" && to.Mark == "" }

func hasTime(list []time.Time, at time.Time) bool { return slices.ContainsFunc(list, at.Equal) }

// canRest tells whether nothing is in the way, and notes whether the agent works.
func (h *Hub) canRest(w *way) error {
	for _, t := range w.now {
		x, _ := h.view(t.ID)
		switch {
		case x.Rewinding:
			return errRewinding
		case x.Compacting:
			return errCompacting
		case x.Asking != nil:
			return errors.New("it still answers a question beside its work")
		case x.Running && x.Status.State == status.Blocked && x.Status.Kind != "plan":
			return errors.New("the agent waits for an answer first")
		case x.Running && (x.Status.State == status.Working || x.Status.State == status.Blocked):
			w.view.Working = true
		}
	}
	for _, t := range w.live {
		x, _ := h.view(t.ID)
		switch {
		case x.Rewinding:
			return errRewinding
		case x.Compacting:
			return errCompacting
		case x.Asking != nil:
			return errors.New("a helper still answers a question beside its work")
		case h.isActive(t.ID), x.Running && x.Status.State == status.Working:
			w.view.Working = true
		}
	}
	h.checkMu.Lock()
	defer h.checkMu.Unlock()
	for _, p := range h.places(w.home.ID) {
		if h.checking[p.ID] != nil {
			return errors.New("a check is still going on, wait until it is done")
		}
	}
	return nil
}

func (h *Hub) wayBack(w *way, to BackTo) error {
	if to.Mark != "" {
		return h.wayToMoment(w, to.Mark)
	}
	at := slices.IndexFunc(w.now, func(t store.Terminal) bool { return t.ID == to.Terminal })
	if at < 0 {
		return errNotFound
	}
	turns, err := h.Result(to.Terminal)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(turns, func(t result.Turn) bool { return t.ID == to.Turn })
	if i < 0 {
		return errGone
	}
	w.view.Ask, w.view.Turns = turns[i].Ask, len(turns)-i
	for _, t := range w.now[at+1:] {
		later, err := h.Result(t.ID)
		if err != nil {
			return err
		}
		w.view.Turns += len(later)
	}
	w.mark = w.known.markOf(to.Terminal, turns, i)
	switch {
	case i > 0:
		w.next, w.fork = slices.Clone(w.now[:at+1]), to.Turn
	case at > 0: // the agent before goes on, which has all that is needed
		w.next = slices.Clone(w.now[:at])
	default:
		t := w.now[0]
		t.Fresh, t.SessionID, t.Prompt, t.Until, t.Forks, t.Dirs = true, "", "", "", nil, nil
		w.next = []store.Terminal{t}
	}
	h.leadThen(w, turns[i].Start)
	return nil
}

// wayToMoment is how a team goes back to right after something. Its lead was in
// the middle of a request then, or rested.
func (h *Hub) wayToMoment(w *way, id string) error {
	i := slices.IndexFunc(w.known.Marks, func(m *Mark) bool { return m.ID == id && m.Kind != "" })
	if i < 0 {
		return errGone
	}
	w.mark, w.node = w.known.Marks[i], w.known.Marks[i]
	at := slices.IndexFunc(w.now, func(t store.Terminal) bool { return t.ID == w.mark.Terminal })
	if at < 0 {
		return errGone
	}
	turns, err := h.present(w.now[at])
	if err != nil {
		return err
	}
	n := after(turns, w.mark.After)
	if n < 0 {
		return errGone
	}
	w.next, w.first = slices.Clone(w.now[:at+1]), n == 0
	if n > 0 && n < len(turns) {
		w.fork = turns[n].ID
	}
	for j, t := range w.now[at:] {
		shown, err := h.Result(t.ID)
		if err != nil {
			return err
		}
		for _, x := range shown {
			if j > 0 || n < len(turns) && !x.Start.Before(turns[n].Start) {
				w.view.Turns++
			}
		}
	}
	h.leadThen(w, w.mark.At)
	if w.noFiles != "" {
		return errTeamUnknown
	}
	return nil
}

// leadThen gives the one that goes on what it had agreed on at the time, and
// finds the files. since is when that was if there is no mark.
func (h *Hub) leadThen(w *way, since time.Time) {
	last := w.now[len(w.now)-1]
	agreed, mark := last, w.mark // now, if it is not known what it was then
	if mark != nil {
		agreed, since = mark.Lead, mark.At
	}
	t := &w.next[len(w.next)-1]
	t.Plan, t.PlanAt, t.PlanState, t.PlanNote, t.PlanReply = agreed.Plan, agreed.PlanAt, agreed.PlanState, agreed.PlanNote, agreed.PlanReply
	t.Parts, t.Proposal = agreed.Parts, agreed.Proposal
	t.Brief, t.BriefAt, t.DoneWhen = agreed.Brief, agreed.BriefAt, agreed.DoneWhen
	t.Record, t.RecordTitle, t.RecordAt, t.Seen = agreed.Record, agreed.RecordTitle, agreed.RecordAt, agreed.Seen
	t.Planning, t.Planned = agreed.Planning, agreed.Planned
	if t.PlanState == "pending" {
		dropProposal(t)
	}
	if isLead(last) {
		t.Log, t.Decides, t.AutoModel = last.Log, last.Decides, last.AutoModel
	}
	t.Log = upTo(t.Log, since, func(e store.Event) time.Time { return e.At })
	t.Asides = upTo(t.Asides, since, func(a store.Aside) time.Time { return a.At })
	t.Queued, t.News = nil, nil
	if mark != nil {
		t.News = mark.News
	}
	for _, m := range w.known.Marks {
		if m.At.Before(since) || m == w.node {
			w.marks = append(w.marks, m)
		}
	}
	switch {
	case w.home.Main:
		w.noFiles = "it works in your folder itself"
	case mark == nil || len(mark.Places) == 0:
		w.noFiles = "they were not kept before this message"
	default:
		w.places = maps.Clone(mark.Places)
		for _, p := range h.places(w.home.ID) {
			if _, ok := w.places[p.ID]; ok {
				continue
			}
			// It came to the conversation later, and nobody has changed it before.
			for _, m := range w.known.Marks {
				if first, ok := m.Places[p.ID]; ok {
					w.places[p.ID] = first
					break
				}
			}
			if _, ok := w.places[p.ID]; !ok {
				w.places, w.noFiles = nil, "they were not kept before this message"
				break
			}
		}
	}
}

func upTo[T any](list []T, end time.Time, at func(T) time.Time) (out []T) {
	for _, x := range list {
		if at(x).Before(end) {
			out = append(out, x)
		}
	}
	return
}

// wayForth is how what was put away comes back.
func (h *Hub) wayForth(w *way) error {
	s := w.known.Shelf
	if s == nil {
		return errors.New("there is nothing to bring back")
	}
	w.next, w.places, w.marks = slices.Clone(s.Terminals), s.Places, s.Marks
	there := map[string]bool{}
	for _, t := range w.next {
		turns, err := h.raw(t, w.known)
		if err != nil {
			return err
		}
		if len(turns) == 0 && !t.Fresh {
			return errors.New("the earlier conversation is not there any more")
		}
		for _, x := range turns {
			there[turnKey(t.ID, x.ID, x.Start)] = true
		}
	}
	for _, t := range w.now {
		turns, err := h.Result(t.ID)
		if err != nil {
			return err
		}
		for _, x := range turns {
			if !there[turnKey(t.ID, x.ID, x.Start)] {
				w.view.Turns++
			}
		}
	}
	if s.Places == nil {
		w.noFiles = "they did not go back"
	}
	h.crewForth(w, s)
	return nil
}

func turnKey(terminal, id string, start time.Time) string {
	return terminal + " " + id + " " + strconv.FormatInt(start.UnixNano(), 10)
}

// Back tells what it would mean to go back to before a request.
func (h *Hub) Back(id string, to BackTo) (BackView, error) {
	w, err := h.findWay(id, to)
	if err != nil {
		return BackView{}, err
	}
	for _, p := range h.places(id) {
		if to, ok := w.places[p.ID]; ok {
			files, err := gitx.Unlike(p.Path, to.Commit)
			if err != nil {
				return BackView{}, err
			}
			w.view.Files += len(files)
		}
	}
	return w.view, nil
}

// GoBack brings a conversation to where it was before a request, or undoes that.
func (h *Hub) GoBack(id string, to BackTo) error {
	h.chatMu.Lock()
	defer h.chatMu.Unlock()
	w, err := h.findWay(id, to)
	if err != nil {
		return err
	}
	files := w.places != nil && (to.Files || to.forth() || w.view.Team)
	switch {
	case w.view.Working && !to.Stop:
		return errStillWorks
	case to.Files && !to.forth() && !files:
		return errors.New("the files cannot go back, " + w.noFiles)
	case files && w.view.Applied && !to.Undo:
		return errApplied
	}
	defer h.changed()
	h.setBack(w.now, true)
	done := h.rewinds(w.now)
	now := w.now
	x, _ := h.view(now[len(now)-1].ID)
	works := x.Running && (x.Status.State == status.Working || x.Status.State == status.Blocked)
	h.halt(now)
	busy, err := h.recall(id)
	if err == nil {
		rested := h.rewinds(h.crewIn(id)) // not before, or nobody sees that they have stopped
		w, err = h.goBackAll(id, to, files, works, busy)
		rested()
	}
	done()
	h.setBack(now, false)
	if err != nil {
		h.sorry(busy)
		return err
	}
	return h.goOn(w)
}

func (h *Hub) goBackAll(id string, to BackTo, files, works bool, busy []store.Terminal) (w *way, err error) {
	for range 100 { // what was applied, the latest first
		if w, err = h.findWayAgain(id, to); err != nil {
			return nil, err
		}
		if !files || !w.view.Applied {
			break
		}
		if err := h.UndoAll(id); err != nil {
			return nil, err
		}
	}
	w.works, w.busy = works, busy
	return w, h.goBack(w, to, files)
}

// rewinds keeps others from the agents until the function it returns is called.
func (h *Hub) rewinds(all []store.Terminal) func() {
	h.mu.Lock()
	for _, t := range all {
		h.besides.rewinding[t.ID] = true
	}
	h.mu.Unlock()
	h.changed()
	return func() {
		h.mu.Lock()
		for _, t := range all {
			delete(h.besides.rewinding, t.ID)
			delete(h.besides.opened, t.ID)
		}
		h.mu.Unlock()
	}
}

// findWayAgain is for when it is us who are in the way.
func (h *Hub) findWayAgain(id string, to BackTo) (*way, error) {
	all, crew := h.talkers(id), h.crewIn(id)
	h.mu.Lock()
	was := maps.Clone(h.besides.rewinding)
	for _, t := range slices.Concat(all, crew) {
		delete(h.besides.rewinding, t.ID)
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		maps.Copy(h.besides.rewinding, was)
		h.mu.Unlock()
	}()
	return h.findWay(id, to)
}

// halt lets agents write down what they were doing, and ends them.
func (h *Hub) halt(all []store.Terminal) {
	var ids []string
	for _, t := range all {
		ids = append(ids, t.ID)
		s, err := h.session(t.ID)
		if x, ok := h.view(t.ID); err != nil || !ok || !x.Running || x.Status.State != status.Working && x.Status.State != status.Blocked || s.Interrupt() != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(h.checks, 5*time.Second)
		h.until(ctx, func() bool {
			x, ok := h.view(t.ID)
			return !ok || !x.Running || x.Status.State != status.Working
		})
		cancel()
		h.Result(t.ID)
	}
	h.stopSessions(ids)
}

// goBack changes the files, the conversations and what is known of them, or
// nothing at all.
func (h *Hub) goBack(w *way, to BackTo, files bool) (err error) {
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	id, old := w.home.ID, w.known.Shelf
	s := &shelf{ID: store.NewID(), Turns: w.view.Turns, Marks: w.known.Marks}
	for i, t := range w.now {
		if t, err = h.terminal(t.ID); err != nil { // its session may have been found only now
			return err
		}
		t.Queued = nil
		t.Owes = w.works && i == len(w.now)-1
		s.Terminals = append(s.Terminals, h.pinned(t))
	}
	if err := errors.Join(h.crewState(s, w.live, w.busy), h.noteEnds(s)); err != nil {
		return err
	}
	done := false
	var made []string // conversations that nobody needs if this fails
	defer func() {
		if !done {
			h.dropMark(s.ID, s.Places)
			h.unlend(lentIDs(w.lent))
			for _, x := range made {
				result.Forget(x)
			}
		}
	}()
	if files {
		if s.Places, err = h.markPlaces(id, s.ID, 2*time.Minute); err != nil {
			return err
		}
	}
	if len(w.lent) > 0 { // to be taken away again if this does not come to its end
		if err := h.marks.begin(id, going{ID: s.ID, Lent: lentIDs(w.lent)}); err != nil {
			return err
		}
		defer h.marks.end(id)
		if err := h.lend(w.lent); err != nil {
			return err
		}
	}
	if files {
		some := w.live
		if !to.forth() {
			for _, x := range w.lent {
				some = append(slices.Clip(some), x.t)
			}
		}
		for _, t := range some {
			c, _, err := h.workspace(t.WorkspaceID)
			if err == nil && c.Parent != "" {
				s.Places[c.ID], err = h.markPlace(c, s.ID, 2*time.Minute)
			}
			if err != nil {
				return err
			}
		}
	}

	last := &w.next[len(w.next)-1]
	if w.first {
		*last = h.anew(*last)
	} else if w.fork != "" {
		last.SessionID = s.Terminals[len(w.next)-1].SessionID
		if to.Text {
			last.Until = w.fork
		} else {
			ctx, cancel := context.WithTimeout(h.checks, 2*time.Minute)
			next, err := h.forkBefore(ctx, *last, w.fork)
			cancel()
			if err != nil {
				return errFork{h.agents.Get(last.Agent).Name, err}
			}
			if *last = next; last.Agent == "claude" {
				made = append(made, last.SessionID)
			}
		}
	}
	for i, x := range w.next {
		if !to.forth() {
			break
		}
		t, m, err := h.asShelved(x, old)
		if err != nil {
			return err
		}
		if w.next[i] = t; m != "" {
			made = append(made, m)
		}
	}
	for i, x := range w.crew {
		var t store.Terminal
		m := ""
		if x.m == nil {
			t, m, err = h.asShelved(x.t, old)
		} else {
			t, m, err = h.talkThen(x.t, x.m)
		}
		if err != nil {
			return err
		}
		if w.crew[i].t = t; m != "" {
			made = append(made, m)
		}
	}

	// What of all that was said is not there any more.
	before, err := h.spentOf(w.known, slices.Concat(s.Terminals, w.live)...)
	if err != nil {
		return err
	}
	for _, t := range w.away {
		if h.hasCopy(t) {
			before = append(before, h.marks.of(t.WorkspaceID).putAway()...)
		}
	}
	there := slices.Clone(w.next)
	for _, x := range w.crew {
		there = append(there, x.t)
	}
	alive, err := h.spentOf(w.known, there...)
	if err != nil {
		return err
	}
	crew, err := h.histories(w, s, old, alive)
	if err != nil {
		return err
	}
	s.Spent = without(before, alive)
	for _, x := range crew { // each copy knows its own
		s.Spent = without(s.Spent, x.putAway())
	}

	next := history{Marks: w.marks, Shelf: s, Spent: w.known.Spent, Undone: w.known.Undone}
	if !to.forth() && old != nil {
		next.Spent = append(slices.Clip(next.Spent), old.Spent...) // it cannot come back any more
	}
	if files {
		s.Then = w.places
		if err := h.marks.begin(id, going{s.ID, s.Places, next, crew, lentIDs(w.lent)}); err != nil {
			return err
		}
		defer h.marks.end(id)
		if err := h.turnBackNow(w.places, next.Undone); err != nil {
			return errors.Join(err, h.turnBackNow(s.Places, nil))
		}
	}
	rewound := &store.Rewound{At: time.Now(), Turns: s.Turns, Files: files, Team: w.node != nil}
	s.At = rewound.At
	if to.forth() && s.Turns == 0 && len(w.away)+len(s.Spent) == 0 && !changedCrew(crew, s) && h.unchanged(s, old) {
		next.Shelf, rewound = nil, nil // the user has only changed their mind
	}
	err = h.store.Update(func(d *store.Data) error {
		at := slices.IndexFunc(d.Terminals, func(t *store.Terminal) bool { return talksIn(t, id) })
		if at < 0 {
			return errNotFound
		}
		rest := store.Remove(d.Terminals, func(t *store.Terminal) bool { return talksIn(t, id) })
		var here []*store.Terminal
		for _, t := range w.next {
			t.Owes = false
			here = append(here, &t)
		}
		d.Terminals = slices.Insert(rest, min(at, len(rest)), here...)
		var back *shelf
		if to.forth() {
			back = old
		}
		putCrew(d, w, back, crew)
		for _, x := range d.Workspaces {
			if x.ID == id {
				x.Rewound, x.Back = rewound, s.ID
			}
			if files && (x.ID == id || x.With == id) {
				x.Check = nil
			}
		}
		return nil
	})
	if err != nil {
		if files {
			err = errors.Join(err, h.turnBackNow(s.Places, nil))
		}
		return err
	}
	done = true
	h.crewNow(w)
	h.settle(withHome(id, next, crew), s.ID, s.Places)
	h.freshen(slices.Concat(w.now, w.live, there))
	return nil
}

// changedCrew tells whether helpers have done something since they went back.
func changedCrew(now map[string]history, s *shelf) bool {
	for id, x := range now {
		if len(without(x.putAway(), s.Known[id].putAway())) > 0 {
			return true
		}
	}
	return false
}

// pinned is an agent that has ended, with the id of its conversation even if it
// has said nothing in it. Else that is not told from the one that comes next.
func (h *Hub) pinned(t store.Terminal) store.Terminal {
	if t.SessionID != "" || !result.Supported(t.Agent) {
		return t
	}
	t.SessionID = "-"
	if w, _, err := h.workspace(t.WorkspaceID); err == nil {
		if _, id, err := result.Read(result.Query{Agent: t.Agent, Dir: w.Path, Since: t.StartedAt, Now: true}); err == nil && id != "" {
			t.SessionID = id
		}
	}
	return t
}

// spentIn lists all requests in the transcripts of terminals.
func (h *Hub) spentIn(all []store.Terminal, known history) (out []spentTurn, err error) {
	for _, t := range all {
		turns, err := h.raw(t, known)
		if err != nil {
			return nil, err
		}
		for _, x := range turns {
			out = append(out, spentOn(t, x))
		}
	}
	return
}

func without(all, some []spentTurn) (out []spentTurn) {
	key := func(x spentTurn) string { return turnKey(x.From, x.ID, x.Start) }
	there := map[string]bool{}
	for _, x := range some {
		there[key(x)] = true
	}
	return append(out, slices.DeleteFunc(slices.Clone(all), func(x spentTurn) bool { return there[key(x)] })...)
}

func talksIn(t *store.Terminal, workspaceID string) bool {
	return t.WorkspaceID == workspaceID && t.Parent == "" && t.Agent != agent.Shell
}

// unchanged tells whether the files are still as they were right after the user
// went back.
func (h *Hub) unchanged(s, old *shelf) bool {
	for id, p := range s.Places {
		w, _, err := h.workspace(id)
		if err != nil {
			return false
		}
		if files, err := gitx.Changed(w.Path, old.Then[id].Commit, p.Commit); err != nil || len(files) > 0 {
			return false
		}
	}
	return true
}

// freshen forgets what was known of the latest turn of agents, and looks again.
func (h *Hub) freshen(all []store.Terminal) {
	h.mu.Lock()
	for _, t := range all {
		delete(h.unread, t.ID)
		delete(h.lastSeen, t.ID)
		delete(h.answers, t.ID)
		delete(h.halted, t.ID)
		delete(h.failed, t.ID)
		delete(h.stuck, t.ID)
		delete(h.besides.contexts, t.ID)
		delete(h.besides.spent, t.ID)
	}
	h.mu.Unlock()
	for _, t := range all {
		if t.Agent == "antigravity" {
			h.tokens.rewound(t.ID)
		}
		h.Result(t.ID)
	}
}

// turnBack makes copies what they were in marks.
func (h *Hub) turnBack(places map[string]place, undone []undone) error {
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	return h.turnBackNow(places, undone)
}

// turnBackNow is for who holds teamMu.
func (h *Hub) turnBackNow(places map[string]place, undone []undone) error {
	h.repoMu.Lock()
	defer h.repoMu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(places)) {
		p := places[id]
		w, _, err := h.workspace(id)
		if err != nil {
			return err
		}
		if err := gitx.GoBack(w.Path, p.Commit, p.Branch); err != nil {
			return err
		}
		if w.Parent != "" {
			err := h.editWorkspace(id, func(w *store.Workspace) { w.From, w.Merged, w.Took = p.From, p.Merged, p.Took })
			if err != nil {
				return err
			}
		}
		// What was applied then and taken back since is here again. The project
		// must not take that out once more when it is brought up to date.
		for _, u := range undone {
			still := slices.ContainsFunc(w.Applied, func(a store.Applied) bool { return a.At.Equal(u.Applied) })
			if u.Place != id || u.Again == "" || still || !hasTime(p.Applied, u.Applied) {
				continue
			}
			err := gitx.Save(w.Path)
			if err == nil {
				err = gitx.Follow(w.Path, u.Again)
			}
			if err != nil { // the same as in Undo
				fmt.Fprintln(os.Stderr, "tengen: the copy did not follow what was taken back:", err)
			}
		}
	}
	return nil
}

// forkBefore returns a terminal that goes on in a copy of its conversation,
// which ends before a request. It looks whether that is right.
func (h *Hub) forkBefore(ctx context.Context, t store.Terminal, before string) (store.Terminal, error) {
	turns, err := h.readTurns(t)
	if err != nil {
		return t, err
	}
	turns = slices.DeleteFunc(turns, func(x result.Turn) bool { return x.Gone })
	i := slices.IndexFunc(turns, func(x result.Turn) bool { return x.ID == before })
	if i < 1 {
		return t, errors.New("this message is not in the conversation any more")
	}
	next := t
	next.Until = ""
	switch t.Agent {
	case "claude":
		next.SessionID = agent.NewSession()
		err = result.ForkClaude(t.SessionID, before, next.SessionID)
	case "codex":
		w, _, e := h.workspace(t.WorkspaceID)
		if e != nil {
			return t, e
		}
		env, e := h.agents.WithAccount(h.withPrograms(cleanEnv(os.Environ())), t.Agent, t.Account)
		if e != nil {
			return t, e
		}
		next.SessionID, err = h.agents.ForkCodex(ctx, t.SessionID, before, turns[i-1].ID, w.Path, env)
	case "antigravity":
		next.SessionID, err = h.forkAgy(ctx, t, turns[i:])
		if err == nil {
			n, _ := strconv.Atoi(before)
			next.Forks = append(slices.Clip(t.Forks), result.Fork{Session: next.SessionID, From: t.SessionID, Before: n})
		}
	default:
		err = errors.New("it has no way for that")
	}
	if err != nil {
		return t, err
	}
	got, err := h.readTurns(next)
	if err == nil {
		got = slices.DeleteFunc(got, func(x result.Turn) bool { return x.Gone })
		if !slices.EqualFunc(got, turns[:i], func(a, b result.Turn) bool { return a.ID == b.ID && a.Ask == b.Ask }) {
			err = fmt.Errorf("its copy has %d messages instead of %d", len(got), i)
		}
	}
	if err != nil && t.Agent == "claude" {
		result.Forget(next.SessionID)
	}
	return next, err
}

// forkAgy opens Antigravity for a moment, because only its own commands can do it.
func (h *Hub) forkAgy(ctx context.Context, t store.Terminal, away []result.Turn) (string, error) {
	defer h.stopSessions([]string{t.ID})
	h.startMu.Lock()
	t.Prompt = ""
	err := h.relaunch(t, true)
	h.startMu.Unlock()
	if err != nil {
		return "", err
	}
	s, err := h.session(t.ID)
	if err != nil {
		return "", err
	}
	if err := s.Settle(30 * time.Second); err != nil {
		return "", err
	}
	var said []string
	for _, x := range away {
		said = append(said, x.Ask)
	}
	opened := func() string {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.besides.opened[t.ID]
	}
	if err := s.ForkBefore(ctx, said, func() bool { return opened() != "" }); err != nil {
		return "", err
	}
	return opened(), nil
}

// beginAgain sends the first message of a conversation in which the user has
// gone back to before the first one.
func (h *Hub) beginAgain(t store.Terminal, m store.Message, planning bool) error {
	w, repo, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return err
	}
	h.mark(t)
	was := t
	t.Agent, t.Model, t.Planning, t.Planned, t.Prompt = m.Agent, m.Model, planning, planning, m.Text
	t.Fresh, t.StartedAt, t.SessionID, t.Account, t.Command = false, time.Now(), "", h.agents.Account(m.Agent), ourName
	t.Briefed = len(h.Tools(t)) > 0
	_, t.Recalled = h.past(t, w, repo)
	if h.agents.PicksSession(t.Agent) {
		t.SessionID = agent.NewSession()
	}
	keep := func(x store.Terminal) error {
		return h.editTerminal(t.ID, func(t *store.Terminal) { *t = x })
	}
	if err := keep(t); err != nil {
		return err
	}
	if err := h.relaunch(t, false); err != nil {
		return errors.Join(err, keep(was))
	}
	return nil
}

// endRewinds puts right what was interrupted when Tengen ended.
func (h *Hub) endRewinds() {
	for id, g := range h.marks.stopped() {
		w, _, err := h.workspace(id)
		if err == nil && w.Back == g.ID {
			next := g.Next
			if w.Rewound == nil {
				next.Shelf = nil
			}
			h.settle(withHome(id, next, g.Crew), g.ID, g.Before)
		} else if err == nil {
			if err := h.turnBack(g.Before, nil); err != nil {
				fmt.Fprintln(os.Stderr, "tengen: files are half gone back:", err)
				continue
			}
			h.dropMark(g.ID, g.Before)
			h.unlend(g.Lent)
		}
		h.marks.end(id)
	}
}
