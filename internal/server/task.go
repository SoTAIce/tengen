package server

import (
	"cmp"
	"errors"
	"strings"

	"tengen/internal/agent"
	"tengen/internal/status"
	"tengen/internal/store"
)

// TaskEdit changes what the user calls a conversation and where it is listed.
// What is nil stays as it is.
type TaskEdit struct {
	Name     *string `json:"name"`
	Pinned   *bool   `json:"pinned"`
	Decides  *bool   `json:"decides"` // whether the lead decides on permissions
	Archived *bool   `json:"archived"`
	// AutoModel is whether the lead chooses models by how hard a part is.
	AutoModel *bool `json:"autoModel"`
}

// EditTask applies an edit to all workspaces of a task. Archiving keeps files
// and conversation, and ends the agents, which use memory while they rest.
func (h *Hub) EditTask(id string, e TaskEdit) error {
	in, own := map[string]bool{}, false
	h.store.View(func(d *store.Data) {
		for _, w := range d.Workspaces {
			if (w.TaskID == id || w.TaskID == "" && w.ID == id) && id != "" && !w.Main {
				in[w.ID], own = true, true
			}
		}
	})
	if !own {
		return errNotFound
	}
	if e.Name != nil {
		if *e.Name = shorten(strings.Join(strings.Fields(*e.Name), " "), 60); *e.Name == "" {
			return errors.New("the name is empty")
		}
	}
	if e.Archived != nil && *e.Archived {
		var stop []string
		for _, t := range h.Snapshot().Terminals {
			if !in[t.WorkspaceID] {
				continue
			}
			if t.Agent != agent.Shell && t.Running && t.Status.State == status.Working {
				return errors.New("an agent is still at work in this conversation, stop it first")
			}
			stop = append(stop, t.ID)
		}
		h.stopSessions(stop)
	}
	defer h.changed()
	return h.store.Update(func(d *store.Data) error {
		for _, w := range d.Workspaces {
			if !in[w.ID] {
				continue
			}
			if e.Name != nil && w.Parent == "" {
				w.Name, w.Named = *e.Name, true
			}
			if e.Pinned != nil {
				w.Pinned = *e.Pinned
			}
			if e.Archived != nil {
				w.Archived = *e.Archived
			}
		}
		for _, t := range d.Terminals {
			if e.Decides != nil && in[t.WorkspaceID] && len(t.Team) > 0 {
				t.Decides = *e.Decides
			}
			if e.AutoModel != nil && in[t.WorkspaceID] && len(t.Team) > 0 {
				t.AutoModel = *e.AutoModel
			}
		}
		return nil
	})
}

// unarchive brings a conversation back that goes on.
func (h *Hub) unarchive(workspaceID string) {
	if w, _, err := h.workspace(workspaceID); err == nil && w.Archived {
		no := false
		h.EditTask(cmp.Or(w.TaskID, w.ID), TaskEdit{Archived: &no})
	}
}
