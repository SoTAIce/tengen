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
	"tengen/internal/gitx"
	"tengen/internal/store"
)

// A conversation can be about several repositories. The first is where its agent
// runs. Each of the others has a copy of its own as well, in a workspace that
// goes with the first one: it has no agent, but it is checked, applied, taken
// back and uploaded like any other.

// places lists the copies of a conversation, the one of its agent first.
func (h *Hub) places(id string) (out []store.Workspace) {
	h.store.View(func(d *store.Data) {
		for _, w := range d.Workspaces {
			if w.ID == id {
				out = append([]store.Workspace{*w}, out...)
			} else if w.With == id {
				out = append(out, *w)
			}
		}
	})
	return
}

func (h *Hub) sides(id string) []store.Workspace {
	return slices.DeleteFunc(h.places(id), func(w store.Workspace) bool { return w.ID == id })
}

// called is the name by which the user knows a repository: the one that it has
// on GitHub, or that of its folder.
func (h *Hub) called(repo store.Repo) string {
	h.syncs.mu.Lock()
	defer h.syncs.mu.Unlock()
	if s := h.syncs.by[repo.ID]; s != nil && s.Page != "" {
		return s.Name[strings.LastIndexByte(s.Name, '/')+1:]
	}
	return repo.Name
}

// AddSide lets a conversation work on one more repository. Its agent is told
// with the next message.
func (h *Hub) AddSide(id, repoID string) (store.Workspace, error) {
	h.sideMu.Lock()
	defer h.sideMu.Unlock()
	w, _, err := h.workspace(id)
	if err != nil {
		return store.Workspace{}, err
	}
	if w.Main || w.Parent != "" || w.With != "" {
		return store.Workspace{}, errors.New("this conversation cannot have more repositories")
	}
	repo, err := h.repo(repoID)
	if err != nil {
		return store.Workspace{}, err
	}
	if repo.Scratch {
		return store.Workspace{}, errors.New("this is not a repository")
	}
	for _, p := range h.places(id) {
		if p.RepoID == repoID {
			return p, nil
		}
	}
	return h.createWorkspace(repo, store.Workspace{TaskID: w.TaskID, Name: w.Name, Named: w.Named, Base: repo.BaseBranch, With: w.ID, Pinned: w.Pinned, Archived: w.Archived}, filepath.Base(w.Path))
}

// place finds the copy of a repository in a conversation by the name that an
// agent gives. Without a name it is the first one.
func (h *Hub) place(id, name string) (store.Workspace, store.Repo, error) {
	var names []string
	for _, w := range h.places(id) {
		repo, err := h.repo(w.RepoID)
		if err != nil {
			return w, repo, err
		}
		if name == "" || strings.EqualFold(name, h.called(repo)) || strings.EqualFold(name, repo.Name) || name == repo.ID {
			return w, repo, nil
		}
		names = append(names, h.called(repo))
	}
	return store.Workspace{}, store.Repo{}, fmt.Errorf("%q is not one of the repositories of this task, choose one of: %s", name, strings.Join(names, ", "))
}

// repoNames is empty unless there is a choice.
func (h *Hub) repoNames(id string) (names []string) {
	all := h.places(id)
	if len(all) < 2 {
		return nil
	}
	for _, w := range all {
		if repo, err := h.repo(w.RepoID); err == nil {
			names = append(names, h.called(repo))
		}
	}
	return
}

// more tells an agent in w about the other repositories.
func (h *Hub) more(w store.Workspace) (dirs []string, about []agent.Repo) {
	home := w
	if w.Parent != "" { // a helper has one of them
		if p, _, err := h.workspace(w.Parent); err == nil {
			home = p
		}
	}
	id := home.ID
	if home.With != "" {
		id = home.With
	}
	all := h.places(id)
	if len(all) < 2 {
		return nil, nil
	}
	for _, p := range all {
		repo, err := h.repo(p.RepoID)
		if err != nil {
			continue
		}
		r := agent.Repo{Name: h.called(repo), Here: p.ID == home.ID}
		if w.Parent == "" && p.ID != w.ID {
			r.Dir, r.Check, r.AskFirst = p.Path, repo.Check, repo.Ask
			dirs = append(dirs, p.Path)
		}
		about = append(about, r)
	}
	return
}

// setupOf adds what the other repositories need before the agent starts, unless
// that was done already.
func (h *Hub) setupOf(id, setup string) (string, []string) {
	quote := func(s string) string { return "'" + strings.ReplaceAll(filepath.ToSlash(s), "'", `'\''`) + "'" }
	var done []string
	for _, w := range h.sides(id) {
		repo, err := h.repo(w.RepoID)
		if err != nil || w.Ready || strings.TrimSpace(repo.Setup) == "" {
			continue
		}
		setup = strings.TrimSpace(setup + "\n(cd " + quote(w.Path) + "\nexport TENGEN_REPO_PATH=" + quote(repo.Path) + " NARWHAL_REPO_PATH=" + quote(repo.Path) + "\n" + repo.Setup + "\n)")
		done = append(done, w.ID)
	}
	return setup, done
}

func (h *Hub) setReady(on bool, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	return h.store.Update(func(d *store.Data) error {
		for _, w := range d.Workspaces {
			if slices.Contains(ids, w.ID) {
				w.Ready = on
			}
		}
		return nil
	})
}

// inRepo says in which of several repositories something went wrong.
type inRepo struct {
	error
	name string
}

func (e inRepo) Unwrap() error { return e.error }

// AcceptAll applies the result of a conversation to all its repositories. What
// can be found out before is, so that nothing is applied if one of them is not
// ready. id can also be one of the others, which is then applied alone.
func (h *Hub) AcceptAll(id string, anyway bool) (AcceptResult, error) {
	all := h.places(id)
	if len(all) < 2 {
		return h.accept(id, anyway, time.Now())
	}
	where := func(w store.Workspace, err error) error {
		if repo, e := h.repo(w.RepoID); e == nil && err != nil {
			return inRepo{err, h.called(repo)}
		}
		return err
	}
	var todo []store.Workspace
	for _, w := range all {
		if repo, err := h.repo(w.RepoID); err != nil {
			return AcceptResult{}, err
		} else if repo.Scratch {
			continue
		}
		d, err := gitx.Diff(w.Path, w.Base)
		if err != nil {
			return AcceptResult{}, where(w, err)
		}
		if len(d.Files) > 0 {
			todo = append(todo, w)
		}
	}
	if len(todo) == 0 {
		return AcceptResult{}, errors.New("there is nothing to apply")
	}
	for _, w := range todo {
		repo, err := h.repo(w.RepoID)
		if err != nil {
			return AcceptResult{}, err
		}
		if err := gitx.Mergeable(h.gitDir(repo), w.Base); err != nil && !repo.Folder {
			return AcceptResult{}, where(w, err)
		}
		if err := h.refresh(w, repo); err != nil {
			return AcceptResult{}, where(w, err)
		}
		if anyway {
			continue
		}
		if c, err := h.passes(w, repo); err != nil {
			return AcceptResult{}, where(w, err)
		} else if c != nil && !c.OK {
			return AcceptResult{Check: c, WorkspaceID: w.ID}, nil
		}
	}
	out, at := AcceptResult{}, time.Now() // the same for all, by which they are taken back together
	for _, w := range todo {
		one, err := h.accept(w.ID, true, at)
		if err != nil {
			return out, where(w, err)
		}
		out.Accepted, out.Check = true, one.Check
	}
	return out, nil
}

// UndoAll takes back what was applied last from a conversation, in all
// repositories where that was.
func (h *Hub) UndoAll(id string) error {
	all := h.places(id)
	var last time.Time
	for _, w := range all {
		if n := len(w.Applied); n > 0 && w.Applied[n-1].At.After(last) {
			last = w.Applied[n-1].At
		}
	}
	if len(all) < 2 || last.IsZero() {
		return h.Undo(id)
	}
	for _, w := range all {
		if n := len(w.Applied); n == 0 || !w.Applied[n-1].At.Equal(last) {
			continue
		}
		if err := h.Undo(w.ID); err != nil {
			if repo, e := h.repo(w.RepoID); e == nil {
				err = inRepo{err, h.called(repo)}
			}
			return err
		}
	}
	return nil
}

// removeGuard is for when a conversation goes.
func (h *Hub) removeGuard(id string) { os.Remove(filepath.Join(h.home, "guards", id+".gitconfig")) }
