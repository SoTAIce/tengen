package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tengen/internal/agent"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
	"tengen/internal/term"
)

// A conversation belongs to a workspace. It can go on with another model, and
// even with another agent, which then gets a terminal of its own and is told
// what was said before.

// ChatTurn is one request in a conversation, and which agent took it.
type ChatTurn struct {
	result.Turn
	Terminal string `json:"terminal"`
	Agent    string `json:"agent"`
	// Back tells whether the user can go back to before it: "files" if those are
	// known as well, "talk" if not, and empty if not at all.
	Back string `json:"back,omitempty"`
}

// Scratch in place of a repository id starts a conversation without a folder.
const Scratch = "scratch"

// scratch returns the empty folder that such conversations start from.
func (h *Hub) scratch() (repo store.Repo, err error) {
	if err := h.prep.wait(); err != nil {
		return repo, err
	}
	h.scratchMu.Lock()
	defer h.scratchMu.Unlock()
	found := false
	h.store.View(func(d *store.Data) {
		if r := store.Find(d.Repos, func(r *store.Repo) bool { return r.Scratch }); r != nil {
			repo, found = *r, true
		}
	})
	if found {
		return repo, nil
	}
	dir := filepath.Join(h.home, "chats")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return repo, err
	}
	return h.initFolder(store.Repo{ID: store.NewID(), Name: "chats", Path: dir, Folder: true, Scratch: true})
}

// talkers lists the terminals of a conversation in the order they took part.
func (h *Hub) talkers(workspaceID string) (out []store.Terminal) {
	h.store.View(func(d *store.Data) {
		for _, t := range d.Terminals {
			if t.WorkspaceID == workspaceID && t.Parent == "" && t.Agent != agent.Shell {
				out = append(out, *t)
			}
		}
	})
	return
}

func (h *Hub) talker(workspaceID string) (store.Terminal, error) {
	all := h.talkers(workspaceID)
	if len(all) == 0 {
		return store.Terminal{}, errors.New("there is no agent in this workspace")
	}
	return all[len(all)-1], nil
}

// Chat returns the whole conversation of a workspace.
func (h *Hub) Chat(workspaceID string) ([]ChatTurn, error) {
	if _, _, err := h.workspace(workspaceID); err != nil {
		return nil, err
	}
	out := []ChatTurn{}
	all := h.talkers(workspaceID)
	if len(all) == 0 { // the copy of a helper
		h.store.View(func(d *store.Data) {
			for _, t := range d.Terminals {
				if t.WorkspaceID == workspaceID && t.Agent != agent.Shell {
					all = append(all, *t)
				}
			}
		})
	}
	for _, t := range all {
		turns, err := h.Result(t.ID)
		if err != nil {
			return nil, err
		}
		if len(turns) == 0 && t.Prompt != "" { // it has not written anything down yet
			turns = []result.Turn{{Ask: agent.WithoutNote(t.Prompt), Start: t.StartedAt}}
		}
		for _, turn := range turns {
			out = append(out, ChatTurn{turn, t.ID, t.Agent, ""})
		}
	}
	h.showBack(workspaceID, out)
	return out, nil
}

// Say sends the next message of a conversation, to the agent and model that m
// names. While the current one works, a change has to wait for its answer.
func (h *Hub) Say(workspaceID string, m store.Message) error {
	h.chatMu.Lock()
	defer h.chatMu.Unlock()
	return h.say(workspaceID, m)
}

func (h *Hub) say(workspaceID string, m store.Message) error {
	t, err := h.talker(workspaceID)
	if err != nil {
		return err
	}
	if m.Text = strings.TrimSpace(m.Text); m.Text == "" {
		return errors.New("empty message")
	}
	if m.Agent == "" {
		m.Agent = t.Agent
	}
	if err := h.agents.Check(m.Agent); err != nil {
		return err
	}
	if err := h.agents.CheckModel(m.Agent, m.Model); err != nil {
		return err
	}
	planning := t.Planning
	if m.Plan != nil {
		planning = *m.Plan
	}
	if planning && (isLead(t) || !h.agents.CanPlan(m.Agent)) {
		return errors.New("this agent cannot only plan")
	}
	if m.Agent != t.Agent || t.Until != "" {
		switch {
		case !result.Supported(t.Agent):
			return fmt.Errorf("what %s said cannot be read, so nobody else can go on with it", t.Agent)
		case isLead(t):
			if err := h.agents.CheckMember(store.Member{Agent: m.Agent, Model: m.Model}); err != nil {
				return err
			}
		}
	}
	x, _ := h.view(t.ID)
	if x.Running && x.Status.State == status.Blocked {
		return errors.New("the agent waits for an answer in its terminal first")
	}
	// It can only work in folders that it was started with.
	place, _, err := h.workspace(workspaceID)
	if err != nil {
		return err
	}
	dirs, about := h.more(place)
	if t.Fresh {
		return h.beginAgain(t, m, planning)
	}
	same := t.Until == "" && slices.Equal(dirs, t.Dirs) && m.Agent == t.Agent && m.Model == t.Model && planning == t.Planning && t.CompactAt == t.CompactSet && t.Effort == t.EffortSet && (!x.Running || t.Account == h.agents.Account(t.Agent))
	// Its CLI takes commands only when it rests.
	if (!same || agent.IsCommand(m.Text)) && x.Running && x.Status.State == status.Working || x.Compacting {
		m.Error = ""
		defer h.changed()
		return h.editTerminal(t.ID, func(t *store.Terminal) { t.Queued = &m })
	}
	h.setHalted(t.ID, false)
	h.unarchive(workspaceID)
	defer h.tellAgain(t.ID)
	if !slices.Equal(dirs, t.Dirs) && m.Agent == t.Agent {
		m.Text += agent.NewRepos(m.Text, about, isLead(t))
	}
	switch {
	case same:
		if x.Status.State != status.Working {
			h.mark(t)
		}
		err := h.Send(t.ID, m.Text)
		if err == nil && x.Status.State == status.Working {
			h.spoke(t.ID, m.Text)
		}
		return err
	case m.Agent == t.Agent && t.Until == "":
		if err := h.canContinue(t); err != nil {
			return err
		}
		h.mark(t)
		if err := h.editTerminal(t.ID, func(t *store.Terminal) { t.Model, t.Planning, t.Planned = m.Model, planning, t.Planned || planning }); err != nil {
			return err
		}
		h.stopSessions([]string{t.ID})
		return h.Send(t.ID, m.Text) // starts it again with the new settings
	}
	return h.handOver(t, m, planning)
}

// handOver lets another agent go on in the same folder.
func (h *Hub) handOver(from store.Terminal, m store.Message, planning bool) error {
	talk, err := h.Chat(from.WorkspaceID)
	if err != nil {
		return err
	}
	var before []string
	for _, turn := range talk {
		s := "User: " + turn.Ask
		if turn.Answer != "" {
			s += "\n\n" + h.agents.Get(turn.Agent).Name + ": " + turn.Answer
		}
		before = append(before, s)
	}
	h.stopSessions([]string{from.ID})
	next := store.Terminal{ID: store.NewID(), WorkspaceID: from.WorkspaceID, Agent: m.Agent, Model: m.Model,
		Prompt: agent.HandOver(m.Text, before), Subagents: from.Subagents, Delegate: from.Delegate, Planning: planning}
	if !isLead(from) {
		_, err = h.OpenTerminal(next, "")
		return err
	}
	// The team goes on under its new lead, with all that was agreed.
	if from, err = h.terminal(from.ID); err != nil {
		return err
	}
	next.Team, next.Levels, next.PlanFirst, next.Decides, next.Log, next.Seen = from.Team, from.Levels, from.PlanFirst, from.Decides, from.Log, from.Seen
	next.Plan, next.PlanAt, next.PlanState, next.PlanNote = from.Plan, from.PlanAt, from.PlanState, from.PlanNote
	next.Parts = from.Parts
	if next.PlanState == "pending" {
		dropProposal(&next)
	}
	next.Brief, next.BriefAt, next.DoneWhen = from.Brief, from.BriefAt, from.DoneWhen
	next.Record, next.RecordTitle, next.RecordAt, next.AutoModel = from.Record, from.RecordTitle, from.RecordAt, from.AutoModel
	if err := h.follow(from.ID, next.ID); err != nil {
		return err
	}
	if _, err := h.OpenTerminal(next, ""); err != nil {
		return errors.Join(err, h.follow(next.ID, from.ID))
	}
	err = h.editTerminal(from.ID, func(t *store.Terminal) {
		t.Log, t.Plan, t.PlanAt, t.PlanState, t.PlanNote, t.Brief, t.BriefAt, t.DoneWhen = nil, "", nil, "", "", "", nil, ""
		t.Parts, t.Proposal = nil, nil
	})
	h.crew.mu.Lock()
	news := h.crew.news[next.ID]
	h.setNews(next.ID, news) // now that it is in the store
	h.crew.mu.Unlock()
	if len(news) > 0 {
		h.tell(next.ID, "")
	}
	return err
}

// Unqueue takes back a message that has not been sent yet.
func (h *Hub) Unqueue(workspaceID string) error {
	t, err := h.talker(workspaceID)
	if err != nil {
		return err
	}
	defer h.changed()
	return h.editTerminal(t.ID, func(t *store.Terminal) { t.Queued = nil })
}

// sendQueued sends a waiting message once the agent has finished.
func (h *Hub) sendQueued(id string) {
	time.Sleep(time.Second) // the transcript is written right after the report
	h.chatMu.Lock()
	defer h.chatMu.Unlock()
	t, err := h.terminal(id)
	x, ok := h.view(id)
	if err != nil || !ok || t.Queued == nil || t.Queued.Error != "" || x.Compacting || x.Running && (x.Status.State == status.Working || x.Status.State == status.Blocked) {
		return
	}
	m := *t.Queued
	if h.editTerminal(id, func(t *store.Terminal) { t.Queued = nil }) != nil {
		return
	}
	if err := h.say(t.WorkspaceID, m); err != nil {
		m.Error = err.Error()
		h.editTerminal(id, func(t *store.Terminal) { t.Queued = &m })
	}
	h.changed()
}

// SetSession is told by an agent which conversation is open in its terminal.
func (h *Hub) SetSession(id, session string) error {
	t, err := h.terminal(id)
	if err != nil || t.SessionID == session || session == "" {
		return err
	}
	if h.agents.PicksSession(t.Agent) || t.Agent != "antigravity" {
		return errors.New("this agent does not choose its conversation")
	}
	h.mu.Lock()
	rewinding := h.besides.rewinding[id]
	if rewinding {
		h.besides.opened[id] = session // see rewindAgy
	}
	h.mu.Unlock()
	if rewinding {
		return nil
	}
	defer h.changed()
	return h.editTerminal(id, func(t *store.Terminal) {
		if t.SessionID != "" && !slices.ContainsFunc(t.Forks, func(f result.Fork) bool { return f.Session == session }) {
			t.Forks = append(t.Forks, result.Fork{Session: session, From: t.SessionID}) // which only counts if it is one
		}
		t.SessionID = session
	})
}

// refreshModels asks the CLIs in the background what they offer.
func (h *Hub) refreshModels() {
	h.syncs.soon.Go(func() {
		if h.agents.RefreshModels(h.checks) {
			h.changed()
		}
	})
}

// Answer chooses an option of the menu in which an agent waits.
//
// verdict and about are for the record: what the user decided on what.
func (h *Hub) Answer(id, menu string, c term.Choice, verdict, about string) error {
	return h.answerFrom("", id, menu, c, verdict, about)
}

// answerFrom is Answer. from is "phone" if the user did it there.
func (h *Hub) answerFrom(from, id, menu string, c term.Choice, verdict, about string) error {
	s, err := h.session(id)
	if err != nil {
		return err
	}
	if err := s.Answer(menu, c); err != nil {
		return err
	}
	if slices.Contains([]string{"allow", "always", "deny", "answer"}, verdict) {
		h.noteWith(id, "", verdict, about, from)
	}
	if verdict == "deny" {
		go h.afterDenial(id, "[Tengen] The user does not allow that. Go on without it, or say in your answer what is missing.")
	}
	return nil
}

// Interrupt stops what an agent is doing now. The conversation stays open.
func (h *Hub) Interrupt(id string) error {
	s, err := h.session(id)
	if err != nil {
		return err
	}
	h.setHalted(id, true)
	return s.Interrupt()
}

// StopTask stops all agents of a task. A lead that only waits for its helpers
// is not woken up for them either, until the user says something.
func (h *Hub) StopTask(id string) error {
	in := map[string]bool{}
	h.store.View(func(d *store.Data) {
		for _, w := range d.Workspaces {
			in[w.ID] = id != "" && (w.TaskID == id || w.ID == id)
		}
	})
	found := false
	var stop []string
	all := h.Snapshot().Terminals
	for _, t := range all {
		if !in[t.WorkspaceID] || t.Agent == agent.Shell {
			continue
		}
		found = true
		if t.Parent == "" || t.Running && t.Status.State == status.Working {
			h.setHalted(t.ID, true) // all of them first, or one would start another
		}
		if t.Running && t.Status.State == status.Working {
			stop = append(stop, t.ID)
		}
	}
	if !found {
		return errNotFound
	}
	var errs []error
	for _, id := range stop {
		if s, err := h.session(id); err == nil {
			errs = append(errs, s.Interrupt())
		}
	}
	return errors.Join(errs...)
}

func (h *Hub) setHalted(id string, on bool) {
	h.mu.Lock()
	if on {
		h.halted[id] = true
		if stop := h.besides.compacting[id]; stop != nil {
			stop()
		}
	} else {
		delete(h.halted, id)
		h.failed[id] = result.Turn{}
	}
	h.mu.Unlock()
	h.changed()
}
