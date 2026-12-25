// Package store keeps the daemon's records in one JSON file.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"tengen/internal/result"
	"tengen/internal/sys"
)

type Repo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	BaseBranch string `json:"baseBranch"`
	Folder     bool   `json:"folder"`             // a plain folder, see gitx.InitFolder
	Got        bool   `json:"got,omitempty"`      // Tengen has downloaded it
	Scratch    bool   `json:"scratch,omitempty"`  // for conversations without a folder
	Setup      string `json:"setup"`              // shell script run in every new worktree
	NoRecord   bool   `json:"noRecord,omitempty"` // of what was done in it, for later conversations
	Check      string `json:"check,omitempty"`    // a command that tells whether a result works
	Ask        string `json:"ask,omitempty"`      // commands, one per line, about which only the user decides
}

// Check is the outcome of the command with which a project is checked.
type Check struct {
	Command string    `json:"command"`
	OK      bool      `json:"ok"`
	Code    int       `json:"code"`             // -1 if it took too long or could not start
	Output  string    `json:"output,omitempty"` // the end of it
	Tree    string    `json:"tree"`             // the state of the files it was about
	At      time.Time `json:"at"`
	Seconds float64   `json:"seconds"`
}

// Applied is a result that was put into the project, to take it back.
type Applied struct {
	At     time.Time `json:"at"`
	Before string    `json:"before"` // commits of the base branch
	After  string    `json:"after"`
	Entry  string    `json:"entry,omitempty"` // in the record of the project
	Title  string    `json:"title,omitempty"` // of the commit
}

// Took is one time that a lead has taken over the files of a helper.
type Took struct {
	At     time.Time `json:"at"`
	Before string    `json:"before"` // commits of the lead
	After  string    `json:"after"`  // empty if there were conflicts, which it had to resolve first
	Head   string    `json:"head"`   // of the helper
}

// Member is an agent of a team, and the model it should use if not its default.
type Member struct {
	Agent string `json:"agent"`
	Model string `json:"model"`
	// As is the name after an @ with which the user gives it a part of the task.
	As string `json:"as,omitempty"`
}

// Event is something that happened between a lead and one of its helpers.
type Event struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // between a lead and a helper: start, ask, reply, more, done, failed,
	// merge, model, tell while it works, stop, compact (the text is the size before and
	// after) and compact-failed; what the user did: you, you-reply, you-more to a helper, or without
	// one allow, always, deny, answer to the agent itself
	Helper string `json:"helper"`
	Text   string `json:"text"`
	With   string `json:"with,omitempty"` // for a start, the model that the lead has chosen, and why; "limit" for one that failed because its plan is used up; "phone" for what the user did there
	Mark   string `json:"mark,omitempty"` // with which the user can go back to right after this
}

// Aside is a question that an agent has answered beside its work. Its own
// conversation knows nothing of that.
type Aside struct {
	At     time.Time `json:"at"`
	Ask    string    `json:"ask"`
	Answer string    `json:"answer,omitempty"`
	Error  string    `json:"error,omitempty"`
	Took   int       `json:"took,omitempty"`   // seconds
	Closed bool      `json:"closed,omitempty"` // the user has read it and wants it out of sight
}

// Message is one that waits until an agent has finished.
type Message struct {
	Text  string `json:"text"`
	Agent string `json:"agent"`
	Model string `json:"model"`
	// Plan switches between planning only and working; nil leaves that as it is.
	Plan  *bool  `json:"plan,omitempty"`
	Error string `json:"error,omitempty"` // why it could not be sent
}

type Workspace struct {
	ID         string     `json:"id"`
	RepoID     string     `json:"repoId"`
	TaskID     string     `json:"taskId"` // shared by the workspaces of one task
	Name       string     `json:"name"`
	Named      bool       `json:"named,omitempty"` // by the user, and not after the first words of the request
	Branch     string     `json:"branch"`          // empty for the main checkout
	Path       string     `json:"path"`
	Base       string     `json:"base"`
	Main       bool       `json:"main"`
	Parent     string     `json:"parent,omitempty"`     // for the copy of a helper, the workspace of its lead
	With       string     `json:"with,omitempty"`       // for another repository of a conversation, the workspace of its agent
	Ready      bool       `json:"ready,omitempty"`      // its setup has been run there
	From       string     `json:"from,omitempty"`       // the commit a helper got its current task on
	Merged     string     `json:"merged,omitempty"`     // last commit of a helper that its lead has taken
	Took       []Took     `json:"took,omitempty"`       // the times that this happened
	Accepted   bool       `json:"accepted"`             // its changes were merged at least once
	AcceptedAt *time.Time `json:"acceptedAt,omitempty"` // the last time
	Applied    []Applied  `json:"applied,omitempty"`    // what was accepted and not taken back
	Undone     string     `json:"undone,omitempty"`     // the commit that took back something others have already
	Check      *Check     `json:"check,omitempty"`
	Rewound    *Rewound   `json:"rewound,omitempty"`  // what the user has gone back behind last
	Back       string     `json:"back,omitempty"`     // the latest time that this happened, see Hub.GoBack
	Archived   bool       `json:"archived,omitempty"` // put away by the user, with everything in it
	Pinned     bool       `json:"pinned,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// Rewound tells that a part of a conversation is put away. It can come back.
type Rewound struct {
	At    time.Time `json:"at"`
	Turns int       `json:"turns"`           // how many requests
	Files bool      `json:"files"`           // the files went back as well
	Again bool      `json:"again,omitempty"` // a helper does something again
	Team  bool      `json:"team,omitempty"`  // it was to a moment in the work of a team, which goes on from there
}

// Part is a piece of a task that a lead wants to give to a helper.
type Part struct {
	Name  string `json:"name"`
	What  string `json:"what"` // what comes out
	Why   string `json:"why"`  // why it needs somebody of its own
	Agent string `json:"agent"`
	Model string `json:"model,omitempty"`
	// By tells who does it instead of a helper of its own: "lead", "nobody", or
	// the number of the part whose helper does this one as well.
	By   string `json:"by,omitempty"`
	Repo string `json:"repo,omitempty"` // in which it is done, if there are several
}

// Proposal is how a lead wants to split a task, or whom it wants to add.
type Proposal struct {
	Text  string    `json:"text"`
	Parts []Part    `json:"parts"`
	At    time.Time `json:"at"`
}

type Terminal struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspaceId"`
	Agent       string     `json:"agent"`
	Prompt      string     `json:"prompt"`
	Subagents   bool       `json:"subagents"`        // the task may be split among subagents
	Delegate    bool       `json:"delegate"`         // parts may go to agents of other models
	Parent      string     `json:"parent,omitempty"` // the terminal whose agent delegated this
	Name        string     `json:"name,omitempty"`   // what a helper is there for
	Model       string     `json:"model,omitempty"`
	Account     string     `json:"account,omitempty"` // the sign-in it was started with, empty for the user's own
	Team        []Member   `json:"team,omitempty"`    // whom a lead may start as helpers
	Levels      int        `json:"levels,omitempty"`  // how deep helpers may nest below it, 1 if not set
	PlanFirst   bool       `json:"planFirst,omitempty"`
	AutoModel   bool       `json:"autoModel,omitempty"` // a lead chooses models by how hard a part is
	Why         string     `json:"why,omitempty"`       // a helper has this model
	Decides     bool       `json:"decides,omitempty"`   // about the permissions of its helpers
	Planning    bool       `json:"planning,omitempty"`  // it may look, but not change anything yet
	Planned     bool       `json:"planned,omitempty"`   // it has planned in this conversation before
	Briefed     bool       `json:"briefed,omitempty"`   // it was told that it may use other models
	Plan        string     `json:"plan,omitempty"`
	PlanAt      *time.Time `json:"planAt,omitempty"`    // when it was submitted
	PlanState   string     `json:"planState,omitempty"` // "pending", "approved" or "changes"
	PlanNote    string     `json:"planNote,omitempty"`  // what the user said about it
	Parts       []Part     `json:"parts,omitempty"`     // what the user has agreed to, by number
	Proposal    *Proposal  `json:"proposal,omitempty"`  // what waits for the user while PlanState is "pending"
	PlanReply   string     `json:"planReply,omitempty"` // what the lead is told about its latest proposal
	Part        int        `json:"part,omitempty"`      // the number of the part that a helper does
	Brief       string     `json:"brief,omitempty"`     // what a lead tells its whole team
	BriefAt     *time.Time `json:"briefAt,omitempty"`
	DoneWhen    string     `json:"doneWhen,omitempty"`    // what has to be true at the end
	After       []string   `json:"after,omitempty"`       // helpers on whose work this one builds
	Log         []Event    `json:"log,omitempty"`         // what happened between it and its helpers
	Record      string     `json:"record,omitempty"`      // what a lead wants later conversations to know
	RecordTitle string     `json:"recordTitle,omitempty"` // what was changed, in a line
	RecordAt    *time.Time `json:"recordAt,omitempty"`
	News        []string   `json:"news,omitempty"`     // for a lead, not read yet
	Owes        bool       `json:"owes,omitempty"`     // a helper that has not answered its lead yet
	Seen        string     `json:"seen,omitempty"`     // the state of its pages that a lead has looked at
	Command     string     `json:"command,omitempty"`  // what our program was called when it was started, if it is told to run it
	Recalled    int        `json:"recalled,omitempty"` // how many earlier results of the project it was told
	Queued      *Message   `json:"queued,omitempty"`
	Asides      []Aside    `json:"asides,omitempty"`     // questions beside the work, the latest ones
	CompactAt   int        `json:"compactAt,omitempty"`  // at how many tokens it makes a summary by itself, 0 for what its CLI does
	CompactSet  int        `json:"compactSet,omitempty"` // the same, as it was started with
	Effort      string     `json:"effort,omitempty"`     // how much it thinks, empty for what its CLI does
	EffortSet   string     `json:"effortSet,omitempty"`  // the same, as it was started with
	Dirs        []string   `json:"dirs,omitempty"`       // other folders it was started with
	SessionID   string     `json:"sessionId"`
	CreatedAt   time.Time  `json:"createdAt"`
	StartedAt   time.Time  `json:"startedAt"` // when its current conversation began
	// Fresh is set when the user went back to before the first message: the next
	// one begins a new conversation. Until is the first request that does not
	// count any more, if its CLI could not go back: another agent has to go on.
	Fresh bool          `json:"fresh,omitempty"`
	Until string        `json:"until,omitempty"`
	Forks []result.Fork `json:"forks,omitempty"`
}

// Note is a review comment on one line of a diff.
type Note struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	File        string `json:"file"`
	Side        string `json:"side"` // "new" or "old"
	Line        int    `json:"line"`
	Code        string `json:"code"`
	Body        string `json:"body"`
}

type Data struct {
	Repos      []*Repo      `json:"repos"`
	Workspaces []*Workspace `json:"workspaces"`
	Terminals  []*Terminal  `json:"terminals"`
	Notes      []*Note      `json:"notes"`
	Removed    []*Repo      `json:"removed,omitempty"` // from the list, with what was set for them
}

type Store struct {
	mu     sync.Mutex
	path   string
	data   Data
	closed bool
}

// Close ends all writing. The file can belong to another process from then on.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}

func Open(home string) (*Store, error) {
	s := &Store{path: filepath.Join(home, "state.json")}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		return nil, err
	}
	// Antigravity took the place of Gemini CLI. Teams from before go on with it.
	for _, t := range s.data.Terminals {
		if t.Queued != nil && t.Queued.Agent == "gemini" {
			t.Queued.Agent, t.Queued.Model = "antigravity", ""
		}
		for i, m := range t.Team {
			if m.Agent == "gemini" {
				t.Team[i] = Member{Agent: "antigravity"}
			}
		}
	}
	return s, nil
}

// View runs f with read access. f must not keep pointers to records.
func (s *Store) View(f func(*Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.data)
}

// Update runs f and saves the result. If f or the save fails, nothing changes.
func (s *Store) Update(f func(*Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("the daemon is shutting down")
	}
	before, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	if err = f(&s.data); err == nil {
		err = s.save()
	}
	if err != nil {
		s.data = Data{}
		if e := json.Unmarshal(before, &s.data); e != nil {
			return errors.Join(err, e)
		}
	}
	return err
}

func (s *Store) save() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(s.path, raw)
}

// WriteFile replaces a private file in one step, so a crash cannot leave half of it.
func WriteFile(path string, raw []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return sys.Retry(func() error { return os.Rename(tmp.Name(), path) })
}

func NewID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func Find[T any](list []*T, ok func(*T) bool) *T {
	for _, x := range list {
		if ok(x) {
			return x
		}
	}
	return nil
}

func Remove[T any](list []*T, drop func(*T) bool) []*T {
	var out []*T
	for _, x := range list {
		if !drop(x) {
			out = append(out, x)
		}
	}
	return out
}
