package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"tengen/internal/agent"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// maxDelegated is how many agents one agent may keep busy at a time.
const maxDelegated = 4

// answerGrace is how long after its end an agent may still write its answer down.
var answerGrace = 10 * time.Second

// Delegates lists the agents that the agent in t may hand work to. Those it
// calls get none themselves, so work cannot be passed on forever.
func (h *Hub) Delegates(t store.Terminal) []agent.Info {
	if !t.Delegate || t.Planning || t.Parent != "" || isLead(t) {
		return []agent.Info{}
	}
	return h.agents.Delegates(t.Agent)
}

// Delegate runs another agent for the agent in terminal id, in the same folder,
// and returns its final answer. Ending ctx stops that agent.
func (h *Hub) Delegate(ctx context.Context, id, agentID, model, task string) (string, error) {
	parent, err := h.terminal(id)
	if err != nil {
		return "", err
	}
	if task = strings.TrimSpace(task); task == "" {
		return "", errors.New("describe the task")
	}
	var names []string
	known := false
	for _, a := range h.Delegates(parent) {
		names = append(names, a.ID)
		known = known || a.ID == agentID
	}
	if !known {
		return "", fmt.Errorf("cannot delegate to %q, choose one of: %s", agentID, strings.Join(names, ", "))
	}

	if model == "default" {
		model = ""
	}
	if err := h.agents.CheckModel(agentID, model); err != nil {
		return "", err
	}

	h.delegateMu.Lock()
	busy := 0
	for _, t := range h.Snapshot().Terminals {
		if t.Parent == id && t.Running {
			busy++
		}
	}
	if busy >= maxDelegated {
		h.delegateMu.Unlock()
		return "", fmt.Errorf("%d delegated agents are still running, wait for one to finish", busy)
	}
	t, err := h.OpenTerminal(store.Terminal{WorkspaceID: parent.WorkspaceID, Agent: agentID, Model: model, Prompt: task, Parent: id}, "")
	h.delegateMu.Unlock()
	if err != nil {
		return "", err
	}

	h.note(id, t.ID, "start", task)
	answer, err := h.finish(ctx, t.ID, 0)
	if err != nil {
		h.stopSessions([]string{t.ID}) // or it would count as one at work
		h.note(id, t.ID, "failed", err.Error())
		return "", fmt.Errorf("%s failed: %w", h.agents.Get(agentID).Name, err)
	}
	h.note(id, t.ID, "done", headline(answer))
	return answer, nil
}

// failure is what a CLI says why it could not go on.
type failure struct {
	why   string
	limit bool // its plan is used up
}

func (f *failure) Error() string { return f.why }

func usedUp(err error) bool {
	var f *failure
	return errors.As(err, &f) && f.limit
}

// finish waits until the agent in terminal id has answered more than seen
// requests, and stops it then: its answer stays readable, and a message starts
// it again. Ending ctx stops it at once.
func (h *Hub) finish(ctx context.Context, id string, seen int) (answer string, err error) {
	var ended time.Time
	waitErr := h.until(ctx, func() bool {
		x, ok := h.view(id)
		if !ok {
			err = errors.New("the user closed this agent")
			return true
		}
		// A question or a sign-in is left to the user, however long that takes.
		over := !x.Running || x.Status.State == status.Done || x.Status.State == status.Error || x.Status.State == status.Idle && x.Status.Reported
		if !over || h.occupied(id) || x.Running && (x.Question != "" || h.leading(id)) {
			ended = time.Time{}
			return false
		}
		if ended.IsZero() {
			ended = time.Now()
		}
		turns, readErr := h.Result(id)
		// Some read what the user says in between only when they are done.
		if readErr == nil && x.Running && h.missed(id, turns) && time.Since(ended) <= answerGrace {
			return false
		}
		var last result.Turn
		if n := len(turns); readErr == nil && n > seen {
			last = turns[n-1]
		}
		switch {
		case x.Halted: // what it said before is no answer
		case last.Failed != "":
			err = &failure{last.Failed, last.Limit}
			return true
		case last.Answer != "" && !last.Unfinished && x.Status.State != status.Error:
			h.stopSessions([]string{id})
			h.Result(id)
			answer = last.Answer
			return true
		}
		if x.Running && time.Since(ended) <= answerGrace {
			return false
		}
		switch {
		case x.Halted:
			err = errors.New(stoppedByUser)
		case x.Status.Msg != "":
			err = &failure{x.Status.Msg, x.Limit}
		case last.Unfinished:
			err = errors.New("it stopped in the middle of the work")
		default:
			err = errors.New("it ended without an answer")
		}
		return true
	})
	if waitErr != nil {
		h.stopSessions([]string{id})
		h.changed()
		return "", waitErr
	}
	return answer, err
}

func (h *Hub) view(id string) (TerminalView, bool) {
	for _, t := range h.Snapshot().Terminals {
		if t.ID == id {
			return t, true
		}
	}
	return TerminalView{}, false
}
