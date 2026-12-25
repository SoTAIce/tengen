package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/result"
	"tengen/internal/store"
)

// Before every message of the user, Tengen marks how things are: the files,
// the place in the conversation, and what a lead has agreed on. With that the
// user can go back to before the message, see rewind.go. All of it is in a file
// for each conversation, beside the main one, which is written all the time.

// markLimit is how long a message waits until the files are marked.
var markLimit = 10 * time.Second

// history is what is kept of a conversation. What is in it is never changed,
// only replaced.
type history struct {
	Marks []*Mark `json:"marks"`
	Shelf *shelf  `json:"shelf,omitempty"`
	// Spent is what was put away and cannot come back. It was paid for.
	Spent  []spentTurn `json:"spent,omitempty"`
	Undone []undone    `json:"undone,omitempty"`
}

// Mark is how things were before a message.
type Mark struct {
	ID       string           `json:"id"`
	At       time.Time        `json:"at"`
	Terminal string           `json:"terminal"`
	After    string           `json:"after,omitempty"` // the last request before, empty if it was the first one
	Lead     store.Terminal   `json:"lead"`            // the one the user talks to, without what is long
	Helpers  []store.Terminal `json:"helpers,omitempty"`
	Places   map[string]place `json:"places,omitempty"` // by workspace; nil if the files could not be marked
	Said     []string         `json:"said,omitempty"`   // of a piece that a helper does again: what was said about it before
}

// place is the state of one copy of the files.
type place struct {
	Commit  string      `json:"commit"` // see gitx.Mark
	Branch  string      `json:"branch,omitempty"`
	Applied []time.Time `json:"applied,omitempty"`
	// Of the copy of a helper, see store.Workspace.
	From   string       `json:"from,omitempty"`
	Merged string       `json:"merged,omitempty"`
	Took   []store.Took `json:"took,omitempty"`
}

// shelf has a whole conversation as it was before the user went back, or
// before they undid that.
type shelf struct {
	ID        string           `json:"id"`
	At        time.Time        `json:"at"`
	Turns     int              `json:"turns"`
	Terminals []store.Terminal `json:"terminals"`
	Places    map[string]place `json:"places,omitempty"` // nil if the files stay
	Then      map[string]place `json:"then,omitempty"`   // the files right after going back
	Marks     []*Mark          `json:"marks"`
	Spent     []spentTurn      `json:"spent"` // what is not in the conversation now
	// Of a helper that does a piece again, see redo.go: the helpers of its own
	// that it had for that, and the commit with which its lead has the earlier
	// result again, if it had taken that over. Took is what the lead got from
	// this shelf when the present state came back, and gives up in return.
	Crew   []store.Terminal  `json:"crew,omitempty"`
	Copies []store.Workspace `json:"copies,omitempty"`
	Again  string            `json:"again,omitempty"`
	Took   []store.Took      `json:"took,omitempty"`
}

// spentTurn is a request that is not in the conversation any more.
type spentTurn struct {
	ID       string           `json:"id"`
	From     string           `json:"from"` // the terminal
	Agent    string           `json:"agent,omitempty"`
	Model    string           `json:"model,omitempty"`
	Start    time.Time        `json:"start"`
	End      time.Time        `json:"end"`
	Tokens   *result.Tokens   `json:"tokens,omitempty"`
	Requests []result.Request `json:"requests,omitempty"`
}

func spentOn(t store.Terminal, x result.Turn) spentTurn {
	return spentTurn{x.ID, t.ID, t.Agent, x.Model, x.Start, x.End, x.Tokens, x.Requests}
}

// undone remembers what was applied and taken back: Again is the commit with
// which a copy keeps it nevertheless, see gitx.Undo.
type undone struct {
	Place   string    `json:"place"`
	Applied time.Time `json:"applied"`
	Again   string    `json:"again"`
}

type marks struct {
	dir string
	mu  sync.Mutex
	by  map[string]*history // by the workspace of the conversation

	mended chan struct{} // closed when what was interrupted is right again; nil if nothing was
}

func (m *marks) path(id string) string { return filepath.Join(m.dir, id+".json") }

func (m *marks) of(id string) history {
	m.mu.Lock()
	defer m.mu.Unlock()
	x, err := m.load(id)
	if err != nil {
		return history{}
	}
	return *x
}

func (m *marks) load(id string) (*history, error) {
	if x := m.by[id]; x != nil {
		return x, nil
	}
	x := &history{}
	raw, err := os.ReadFile(m.path(id))
	if err == nil {
		err = json.Unmarshal(raw, x)
	} else if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	m.by[id] = x
	return x, nil
}

// edit changes a history. f gets a copy, whose lists must be replaced and not
// written into.
func (m *marks) edit(id string, f func(*history)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, err := m.load(id)
	if err != nil {
		return err
	}
	x := *old
	x.Marks, x.Spent, x.Undone = slices.Clip(x.Marks), slices.Clip(x.Spent), slices.Clip(x.Undone)
	f(&x)
	raw, err := json.Marshal(x)
	if err != nil {
		return err
	}
	if err := errors.Join(os.MkdirAll(m.dir, 0o700), store.WriteFile(m.path(id), raw)); err != nil {
		return err
	}
	m.by[id] = &x
	return nil
}

func (m *marks) forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.by, id)
	os.Remove(m.path(id))
	os.Remove(m.path(id) + ".going")
}

// mark is called right before a message of the user begins a new turn. It never
// keeps the message from being sent: the user cannot go back to there then.
func (h *Hub) mark(t store.Terminal) {
	if t.Parent == "" {
		h.markPiece(t)
	}
}

// markPiece does so for a helper as well, before it begins with something.
func (h *Hub) markPiece(t store.Terminal) {
	if !result.Supported(t.Agent) {
		return
	}
	m := &Mark{ID: store.NewID(), Terminal: t.ID, Lead: t}
	if _, err := h.terminal(t.ID); err == nil { // else it is only being opened
		turns, err := h.readTurns(t)
		if err != nil {
			return
		}
		for _, x := range turns {
			if x.ID == t.Until && x.ID != "" {
				break
			}
			if !x.Gone {
				m.After = x.ID
			}
		}
	}
	m.Lead.Prompt, m.Lead.Log, m.Lead.Asides, m.Lead.News, m.Lead.Queued = "", nil, nil, nil, nil
	var err error
	if m.Places, err = h.markPlaces(t.WorkspaceID, m.ID, markLimit); err != nil {
		fmt.Fprintln(os.Stderr, "tengen: the files were not marked:", err)
	}
	m.At = time.Now()
	if err := h.marks.edit(t.WorkspaceID, func(x *history) { x.Marks = append(x.Marks, m) }); err != nil {
		fmt.Fprintln(os.Stderr, "tengen: a message was not marked:", err)
	}
}

// markPlaces keeps the files of a conversation, in all its copies or in none.
func (h *Hub) markPlaces(id, name string, limit time.Duration) (map[string]place, error) {
	end, out := time.Now().Add(limit), map[string]place{}
	for _, w := range h.places(id) {
		if w.Main {
			return nil, nil // the folder of the user is not ours to turn back
		}
		p, err := h.markPlace(w, name, time.Until(end))
		if err != nil {
			h.dropMark(name, out)
			return nil, err
		}
		out[w.ID] = p
	}
	return out, nil
}

func (h *Hub) markPlace(w store.Workspace, name string, limit time.Duration) (place, error) {
	commit, err := gitx.Mark(w.Path, w.ID+"/"+name, limit)
	if err != nil {
		return place{}, err
	}
	p := place{Commit: commit, Branch: gitx.CurrentBranch(w.Path), From: w.From, Merged: w.Merged, Took: w.Took}
	for _, a := range w.Applied {
		p.Applied = append(p.Applied, a.At)
	}
	return p, nil
}

func (h *Hub) dropMark(name string, places map[string]place) {
	for id := range places {
		if _, repo, err := h.workspace(id); err == nil {
			gitx.DropMarks(h.gitDir(repo), id+"/"+name)
		}
	}
}

// forgetMarks is for when a workspace is removed.
func (h *Hub) forgetMarks(w store.Workspace, repo store.Repo) {
	if s := h.marks.of(w.ID).Shelf; s != nil {
		h.forgetShelved(w.ID, s)
	}
	h.marks.forget(w.ID)
	gitx.DropMarks(h.gitDir(repo), w.ID+"/")
}

// forgetShelved drops what is known of terminals that only a shelf still has,
// and their copies of the files.
func (h *Hub) forgetShelved(workspaceID string, s *shelf) {
	for _, t := range append(slices.Clone(s.Terminals), s.Crew...) {
		if _, err := h.terminal(t.ID); err != nil {
			h.tokens.forget(t.ID)
			h.feed.forget(t.ID)
			os.RemoveAll(h.looksOf(t.ID))
		}
	}
	for _, w := range s.Copies {
		repo, err := h.repo(w.RepoID)
		if _, _, there := h.workspace(w.ID); there == nil || err != nil {
			continue
		}
		h.forgetMarks(w, repo)
		h.removeGuard(w.ID)
		h.repoMu.Lock()
		_, err = gitx.RemoveWorktree(h.gitDir(repo), w.Path, w.Branch, w.Base, true)
		gitx.DeleteBranch(h.gitDir(repo), w.Branch)
		h.repoMu.Unlock()
		if err != nil {
			fmt.Fprintln(os.Stderr, "tengen: the copy of a helper was not removed:", err)
		}
	}
	if s.Again != "" {
		if _, repo, err := h.workspace(workspaceID); err == nil {
			gitx.DropMarks(h.gitDir(repo), workspaceID+"/"+s.ID+againMark)
		}
	}
}

// apart takes what is not in a conversation any more out of the turns in its
// transcript. gone is all of that, with what was put away before, and spent
// what it took. The first terminal of a conversation, which always stays,
// answers for what terminals took that are put away themselves.
func (h *Hub) apart(t store.Terminal, turns []result.Turn) (kept []result.Turn, gone []spentTurn, spent *result.Tokens) {
	var x history
	first := true
	if t.Parent == "" && t.Agent != agent.Shell {
		x = h.marks.of(t.WorkspaceID)
		all := h.talkers(t.WorkspaceID)
		first = len(all) == 0 || all[0].ID == t.ID
	} else if h.hasCopy(t) {
		x = h.marks.of(t.WorkspaceID)
	}
	away := x.Spent
	if x.Shelf != nil {
		away = append(slices.Clip(away), x.Shelf.Spent...)
	}
	if t.Agent == "antigravity" {
		turns = h.spreadAgy(t, turns, away)
	}
	over := false
	for _, turn := range turns {
		over = over || t.Until != "" && turn.ID == t.Until
		if turn.Gone || over {
			g := spentOn(t, turn)
			g.Agent = ""
			gone = append(gone, g)
		} else {
			kept = append(kept, turn)
		}
	}
	if first {
		for _, g := range away {
			if g.Agent == t.Agent {
				g.Agent = ""
			}
			gone = append(gone, g)
		}
	}
	for _, g := range gone {
		spent = spent.Add(g.Tokens)
	}
	return
}

// spreadAgy tells which turn of Antigravity took what. Its numbers have only a
// time, so those that are put away have to be looked at as well.
func (h *Hub) spreadAgy(t store.Terminal, turns []result.Turn, away []spentTurn) []result.Turn {
	type mixed struct {
		result.Turn
		at int // in turns, or -1
	}
	var all []mixed
	for i, x := range turns {
		all = append(all, mixed{x, i})
	}
	for _, g := range away {
		if g.From == t.ID {
			all = append(all, mixed{result.Turn{Start: g.Start}, -1})
		}
	}
	slices.SortStableFunc(all, func(a, b mixed) int { return a.Start.Compare(b.Start) })
	list := make([]result.Turn, len(all))
	for i, x := range all {
		list[i] = x.Turn
	}
	result.Spread(list, h.tokens.of(t.ID))
	out := make([]result.Turn, len(turns))
	for i, x := range all {
		if x.at >= 0 {
			out[x.at] = list[i]
		}
	}
	return out
}

// before finds the mark that was made right before a request. Without a known
// place in the conversation the time would not be enough: the user can also have
// typed something in the terminal.
func (x history) before(terminal, after string, since, start time.Time) *Mark {
	for _, m := range slices.Backward(x.Marks) {
		if m.Terminal == terminal && m.After == after && !m.At.Before(since) && !m.At.After(start.Add(2*time.Second)) {
			return m
		}
	}
	return nil
}

// markOf finds the mark for the i-th of the requests that a terminal shows.
func (x history) markOf(terminal string, turns []result.Turn, i int) *Mark {
	if i == 0 {
		return x.before(terminal, "", time.Time{}, turns[i].Start)
	}
	return x.before(terminal, turns[i-1].Last, turns[i-1].Start.Truncate(time.Second), turns[i].Start)
}

// showBack notes which requests of a conversation the user can go back to.
func (h *Hub) showBack(workspaceID string, talk []ChatTurn) {
	x := h.marks.of(workspaceID)
	talkers := map[string]bool{}
	for _, t := range h.talkers(workspaceID) {
		talkers[t.ID] = true
	}
	var turns []result.Turn
	for i := range talk {
		if i > 0 && talk[i-1].Terminal != talk[i].Terminal {
			turns = nil
		}
		turns = append(turns, talk[i].Turn)
		if talk[i].ID == "" || !talkers[talk[i].Terminal] {
			continue
		}
		talk[i].Back = "talk"
		if m := x.markOf(talk[i].Terminal, turns, len(turns)-1); m != nil && len(m.Places) > 0 {
			talk[i].Back = "files"
		}
	}
}

// going notes that files are being turned back, in case Tengen ends meanwhile.
type going struct {
	ID     string           `json:"id"` // that the workspace gets when all is done
	Before map[string]place `json:"before"`
	Next   history          `json:"next"`
}

func (m *marks) begin(id string, g going) error {
	raw, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return errors.Join(os.MkdirAll(m.dir, 0o700), store.WriteFile(m.path(id)+".going", raw))
}

func (m *marks) end(id string) { os.Remove(m.path(id) + ".going") }

// stopped lists the conversations where that has happened.
func (m *marks) stopped() (out map[string]going) {
	paths, _ := filepath.Glob(filepath.Join(m.dir, "*.json.going"))
	for _, p := range paths {
		var g going
		if raw, err := os.ReadFile(p); err != nil || json.Unmarshal(raw, &g) != nil {
			continue
		}
		if out == nil {
			out = map[string]going{}
		}
		out[strings.TrimSuffix(filepath.Base(p), ".json.going")] = g
	}
	return
}
