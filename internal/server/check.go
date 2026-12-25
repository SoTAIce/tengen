package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"tengen/internal/gitx"
	"tengen/internal/store"
	"tengen/internal/sys"
	"tengen/internal/tools"
)

// Agents can say that everything passes without having run anything. So the
// user can name a command for a project that Tengen runs by itself: when an
// agent stops, and before a result is applied.

// checkLimit is how long a check may take.
var checkLimit = 10 * time.Minute

const (
	keptOutput = 6000 // characters of what a check prints
	toldOutput = 600  // of that, for the agent, which can run it itself
	mostTold   = 3    // times an hour, whatever goes wrong
)

// alone waits until no check runs in a workspace, and keeps others from
// beginning until the function it returns is called.
func (h *Hub) alone(id string) func() {
	h.checkMu.Lock()
	for h.checking[id] != nil {
		done := h.checking[id]
		h.checkMu.Unlock()
		<-done
		h.checkMu.Lock()
	}
	done := make(chan struct{})
	h.checking[id] = done
	h.checkMu.Unlock()
	return func() {
		h.checkMu.Lock()
		delete(h.checking, id)
		h.checkMu.Unlock()
		close(done)
	}
}

// check runs the command of the project in a copy. If nothing has changed since
// the last time, it returns what came out then.
func (h *Hub) check(w store.Workspace, repo store.Repo) (*store.Check, error) {
	command := strings.TrimSpace(repo.Check)
	if command == "" {
		return nil, nil
	}
	defer h.changed()
	defer h.alone(w.ID)()
	tree, err := gitx.Tree(w.Path)
	if err != nil {
		return nil, err
	}
	if now, _, err := h.workspace(w.ID); err != nil {
		return nil, err
	} else if c := now.Check; c != nil && c.Command == command && c.Tree == tree {
		return c, nil
	}
	h.changed()
	c := h.runCheck(w, repo, command)
	if h.checks.Err() != nil {
		return nil, errors.New("the daemon is shutting down")
	}
	c.Tree = tree
	if after, err := gitx.Tree(w.Path); err == nil {
		c.Tree = after // it can write files itself
	}
	return c, h.store.Update(func(d *store.Data) error {
		if x := store.Find(d.Workspaces, func(x *store.Workspace) bool { return x.ID == w.ID }); x != nil {
			x.Check = c
		}
		return nil
	})
}

func (h *Hub) runCheck(w store.Workspace, repo store.Repo, command string) *store.Check {
	begun := time.Now()
	c := &store.Check{Command: command, Code: -1}
	out := &tail{most: 4 * keptOutput}
	defer func() {
		c.At, c.Seconds = time.Now(), time.Since(begun).Seconds()
		c.Output = lastOf(strings.TrimSpace(escapeCodes.ReplaceAllString(strings.ToValidUTF8(string(out.data), "?"), "")), keptOutput)
	}()
	sh, err := tools.Shell(gitx.Program())
	if err != nil {
		fmt.Fprintln(out, err)
		return c
	}
	ctx, cancel := context.WithTimeout(h.checks, checkLimit)
	defer cancel()
	cmd := exec.Command(sh, "-c", command)
	cmd.Dir, cmd.Stdout, cmd.Stderr = w.Path, out, out
	cmd.Env = append(h.withPrograms(cleanEnv(os.Environ())), "CI=1", "NO_COLOR=1", "TENGEN_REPO_PATH="+repo.Path, "NARWHAL_REPO_PATH="+repo.Path)
	cmd.WaitDelay = 2 * time.Second // what goes on in the background keeps the output open
	sys.Group(cmd)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(out, err)
		return c
	}
	ended := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			sys.EndGroup(cmd)
		case <-ended:
		}
	}()
	err = cmd.Wait()
	close(ended)
	sys.EndGroup(cmd) // servers that it has started and left behind
	if ctx.Err() != nil {
		fmt.Fprintf(out, "\n[Tengen] Stopped after %s.\n", checkLimit)
		return c
	}
	c.Code = cmd.ProcessState.ExitCode()
	c.OK = c.Code == 0
	return c
}

// tail keeps the end of what is written to it.
type tail struct {
	data []byte
	most int
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if n := len(t.data) - t.most; n > t.most {
		t.data = slices.Clone(t.data[n:])
	}
	return len(p), nil
}

var escapeCodes = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\r`)

func lastOf(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "…" + string(r[len(r)-n:])
	}
	return s
}

// checked tells whether something has to be checked when t stops.
func (h *Hub) checked(t store.Terminal) bool {
	if t.Parent != "" || t.Planning {
		return false
	}
	for _, w := range h.places(t.WorkspaceID) {
		if repo, err := h.repo(w.RepoID); err == nil && !w.Main && !repo.Scratch && strings.TrimSpace(repo.Check) != "" {
			return true
		}
	}
	return false
}

// checkFails checks what t has made. If that fails for the first time since the
// user has asked, it returns what t is told about it, and where that was.
func (h *Hub) checkFails(t store.Terminal, asked time.Time) (text, workspaceID string) {
	all := h.places(t.WorkspaceID)
	for i, w := range all {
		repo, err := h.repo(w.RepoID)
		if err != nil || strings.TrimSpace(repo.Check) == "" {
			continue
		}
		if s := h.checkFailsIn(t, w, repo, asked); s != "" && text == "" { // the others are checked too, for the user
			if text, workspaceID = s, w.ID; i > 0 {
				text = "In " + w.Path + ": " + s
			}
		}
	}
	return
}

func (h *Hub) checkFailsIn(t store.Terminal, w store.Workspace, repo store.Repo, asked time.Time) string {
	if d, err := gitx.Diff(w.Path, w.Base); err != nil || len(d.Files) == 0 {
		return ""
	}
	c, err := h.check(w, repo)
	if err != nil || c == nil || c.OK || c.Code == 126 || c.Code == 127 { // without the program, only the user can help
		return ""
	}
	now, err := h.terminal(t.ID)
	if err != nil {
		return ""
	}
	told := 0
	for _, e := range now.Log {
		if e.Kind == "check" && e.At.After(asked) {
			return ""
		} else if e.Kind == "check" && time.Since(e.At) < time.Hour {
			told++
		}
	}
	if told >= mostTold {
		return ""
	}
	how := fmt.Sprintf("ended with %d", c.Code)
	if c.Code < 0 {
		how = "did not end by itself"
	}
	// In one line, because it is typed into a command line.
	return fmt.Sprintf("Tengen has run the check of this project and it failed: `%s` %s. Run it to see why, and put it right; do not change the check itself to make it pass. If the reason has nothing to do with your work, say so in your answer. The end of what it printed: %s",
		strings.Join(strings.Fields(c.Command), " "), how, lastOf(strings.Join(strings.Fields(c.Output), " "), toldOutput))
}

// guessCheck proposes a command for a project that has tests.
func guessCheck(dir string) string {
	has := func(patterns ...string) bool {
		return slices.ContainsFunc(patterns, func(p string) bool {
			found, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(p)))
			return len(found) > 0
		})
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var p struct{ Scripts map[string]string }
		if json.Unmarshal(raw, &p) == nil && p.Scripts["test"] != "" && !strings.Contains(p.Scripts["test"], "no test specified") {
			return "npm test"
		}
	}
	switch {
	case has("test/*.test.*js", "test/test*.*js", "tests/*.test.*js", "*.test.js", "*.test.mjs", "src/*.test.js", "src/*.test.mjs"):
		return "node --test"
	case has("go.mod"):
		return "go vet ./... && go test ./..."
	case has("Cargo.toml"):
		return "cargo test"
	case has("tests/test_*.py", "test_*.py", "test/test_*.py", "pytest.ini"):
		return "python -m pytest"
	}
	return ""
}

// AcceptResult tells whether a result was applied, or why not.
type AcceptResult struct {
	Accepted bool         `json:"accepted"`
	Check    *store.Check `json:"check,omitempty"`
	// WorkspaceID is where that was, if there are several repositories.
	WorkspaceID string `json:"workspaceId,omitempty"`
}

// passes checks a result as it will be in the project, together with what has
// come into it since the task began.
func (h *Hub) passes(w store.Workspace, repo store.Repo) (*store.Check, error) {
	if strings.TrimSpace(repo.Check) == "" {
		return nil, nil
	}
	if err := h.refresh(w, repo); err != nil {
		return nil, err
	}
	return h.check(w, repo)
}

// refresh brings into a result what has come into the project meanwhile.
func (h *Hub) refresh(w store.Workspace, repo store.Repo) error {
	// A check that is going on must not count for what comes in meanwhile.
	defer h.alone(w.ID)()
	team, title := len(h.copies(w.ID)) > 0, h.outcome(w).titled(w)
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	h.repoMu.Lock()
	defer h.repoMu.Unlock()
	if repo.Folder {
		if err := gitx.Snapshot(h.gitDir(repo)); err != nil {
			return err
		}
	}
	behind, err := gitx.Behind(w.Path, w.Base)
	if err != nil || !behind {
		return err
	}
	if team {
		if err := gitx.Save(w.Path); err != nil {
			return err
		}
	} else if dirty, err := gitx.Dirty(w.Path); err != nil {
		return err
	} else if dirty {
		if err := gitx.Commit(w.Path, title); err != nil {
			return err
		}
	}
	return gitx.Update(w.Path, w.Base)
}

// Undo takes back what was applied last from a conversation. Its files are
// there still, to be put right and applied again.
func (h *Hub) Undo(id string) error {
	w, repo, err := h.workspace(id)
	if err != nil {
		return err
	}
	if len(w.Applied) == 0 {
		return errors.New("nothing of this conversation can be taken back")
	}
	conversation := cmp.Or(w.With, w.ID)
	for _, t := range append(h.talkers(conversation), h.crewIn(conversation)...) {
		if v, ok := h.view(t.ID); ok && v.Running && v.Status.State == "working" {
			return errors.New("an agent is still at work in this conversation, stop it first")
		}
	}
	last := w.Applied[len(w.Applied)-1]
	zh := isHan(cmp.Or(last.Title, w.Name))
	message := "Undo: " + cmp.Or(last.Title, w.Name)
	if zh {
		message = "撤销：" + cmp.Or(last.Title, w.Name)
	}
	again := ""
	err = func() error {
		h.teamMu.Lock()
		defer h.teamMu.Unlock()
		h.repoMu.Lock()
		defer h.repoMu.Unlock()
		if repo.Folder {
			if err := gitx.Snapshot(h.gitDir(repo)); err != nil {
				return err
			}
		}
		if again, err = gitx.Undo(h.gitDir(repo), cmp.Or(w.Base, repo.BaseBranch), last.Before, last.After, message, cmp.Or(last.Title, w.Name)); err != nil {
			return err
		}
		if dirty, err := gitx.Dirty(w.Path); err == nil && dirty {
			if len(h.copies(id)) > 0 {
				gitx.Save(w.Path)
			} else {
				gitx.Commit(w.Path, cmp.Or(last.Title, w.Name))
			}
		}
		return nil
	}()
	if err != nil {
		return err
	}
	takenBack := ""
	if gitx.IsUploaded(repo.Path, repo.BaseBranch, last.After) && !repo.Folder {
		takenBack, _ = gitx.Head(repo.Path)
	}
	defer h.lookSoon(repo) // when it is noted down
	if err := h.marks.edit(conversation, func(x *history) { x.Undone = append(x.Undone, undone{id, last.At, again}) }); err != nil {
		fmt.Fprintln(os.Stderr, "tengen: it was not noted what was taken back:", err)
	}
	if err := gitx.Follow(w.Path, again); err != nil { // the project is right, and that is what counts
		fmt.Fprintln(os.Stderr, "tengen: the copy did not follow what was taken back:", err)
	}
	if err := h.strikeRecord(repo, w, last, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "tengen: the record of the project was not changed:", err)
	}
	defer h.changed()
	return h.store.Update(func(d *store.Data) error {
		x := store.Find(d.Workspaces, func(x *store.Workspace) bool { return x.ID == id })
		if x == nil || len(x.Applied) == 0 {
			return nil
		}
		x.Applied = x.Applied[:len(x.Applied)-1]
		x.Accepted, x.AcceptedAt, x.Undone = false, nil, takenBack
		if n := len(x.Applied); n > 0 {
			x.Accepted, x.AcceptedAt = true, &x.Applied[n-1].At
		}
		return nil
	})
}

// crewIn lists the helpers in the conversation of a workspace.
func (h *Hub) crewIn(workspaceID string) (out []store.Terminal) {
	for _, t := range h.talkers(workspaceID) {
		out = append(out, h.crewOf(t.ID)...)
	}
	return
}

// asksFirst tells whether the user wants to decide on a command alone.
func asksFirst(list, command string) bool {
	bare := func(s string) string {
		return strings.Join(strings.Fields(strings.ToLower(quotes.Replace(s))), " ")
	}
	command = bare(command)
	return slices.ContainsFunc(strings.Split(list, "\n"), func(l string) bool {
		l = bare(l)
		return l != "" && strings.Contains(command, l)
	})
}
