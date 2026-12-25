// Package agent knows how to start each coding agent.
package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"tengen/internal/store"
	"tengen/internal/tools"
)

// Shell is the pseudo agent that opens a plain login shell.
const Shell = "shell"

// Def describes one agent. In arguments "{prompt}" and "{session}" are
// replaced; they stay separate arguments, so no shell quoting is involved.
type Def struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	// PromptArgs are appended when a task is given at start. Without them the
	// agent cannot take a task on its command line.
	PromptArgs []string `json:"promptArgs,omitempty"`
	// SessionArgs give a new conversation a known id, ResumeArgs reopen it.
	SessionArgs []string `json:"sessionArgs,omitempty"`
	ResumeArgs  []string `json:"resumeArgs,omitempty"`
	// AutoArgs are used in worktrees only. There the agent may edit files
	// without asking, because nothing reaches the main checkout by itself.
	AutoArgs []string `json:"autoArgs,omitempty"`
	// PlanArgs take the place of AutoArgs while the agent only makes a plan. It
	// can read then, and has to ask before it changes anything.
	PlanArgs []string `json:"planArgs,omitempty"`
	// WorkArgs end planning in agents that remember in a conversation what they
	// were allowed to do.
	WorkArgs []string `json:"workArgs,omitempty"`
	// ModelArgs select a model, which replaces "{model}".
	ModelArgs []string `json:"modelArgs,omitempty"`
	// Models are suggestions besides those the CLI itself lists.
	Models []string `json:"models,omitempty"`

	// Package is the npm package to install when the command is missing, or an
	// address for tools.InstallBinary.
	Package string `json:"-"`
	// Reports marks agents that tell what they are doing, so that silence
	// at the start means they wait for a sign-in and not that they are done.
	Reports     bool `json:"-"`
	canDelegate bool // Connect knows how to give it the delegate tool
}

// The prompt always follows "--" where the CLI allows it, so that a task such
// as "--help is broken" is not read as an option.
var builtin = map[string]Def{
	"claude": {Name: "Claude Code", Command: "claude", ModelArgs: []string{"--model", "{model}"}, Package: "@anthropic-ai/claude-code", Reports: true, canDelegate: true,
		// Its own way to end a plan is a menu in the terminal. Without that tool the
		// plan is its answer, which the user approves in the conversation.
		PlanArgs: []string{"--permission-mode", "plan", "--disallowedTools", "ExitPlanMode"},
		AutoArgs: []string{"--permission-mode", "acceptEdits"}, PromptArgs: []string{"--", "{prompt}"},
		SessionArgs: []string{"--session-id", "{session}"}, ResumeArgs: []string{"--resume", "{session}"}},
	// Codex edits its own folder without asking by default, and picks its session id itself.
	"codex": {Name: "Codex", Command: "codex", ModelArgs: []string{"--model", "{model}"}, Package: "@openai/codex", Reports: true, canDelegate: true,
		PlanArgs:   []string{"--sandbox", "read-only", "--ask-for-approval", "on-request"},
		WorkArgs:   []string{"--sandbox", "workspace-write", "--ask-for-approval", "on-request"},
		PromptArgs: []string{"--", "{prompt}"}, ResumeArgs: []string{"resume", "{session}"}},
	// Google's Antigravity CLI, which took the place of Gemini CLI. It gets no
	// shared server, which would run without the settings from Connect.
	"antigravity": {Name: "Antigravity", Command: "agy", ModelArgs: []string{"--model", "{model}"}, Package: tools.Antigravity, Reports: true, canDelegate: true,
		Args: []string{"--no-server"}, AutoArgs: []string{"--mode", "accept-edits"}, PromptArgs: []string{"--prompt-interactive", "{prompt}"},
		ResumeArgs: []string{"--conversation", "{session}"}},
	"opencode": {Name: "OpenCode", Command: "opencode", PromptArgs: []string{"--prompt", "{prompt}"}},
	"cursor":   {Name: "Cursor", Command: "cursor-agent", PromptArgs: []string{"--", "{prompt}"}},
	"copilot":  {Name: "GitHub Copilot", Command: "copilot", PromptArgs: []string{"--interactive", "{prompt}"}},
	"grok":     {Name: "Grok", Command: "grok", PromptArgs: []string{"--", "{prompt}"}},
}

// Install fetches a missing agent, or its newest version.
func (r *Registry) Install(ctx context.Context, id string, update bool, out io.Writer) ([]string, error) {
	d := r.defs[id]
	var err error
	switch {
	case d.Package == "":
		return nil, fmt.Errorf("tengen cannot install %q", id)
	case strings.HasPrefix(d.Package, "https://"):
		err = tools.InstallBinary(ctx, r.home, id, d.Package, d.Command, update, out)
	default:
		err = tools.Install(ctx, r.home, id, d.Package, d.Command, update, out)
	}
	return tools.Find(r.home, id, d.Command), err
}

type Registry struct {
	home string
	self string // this program, which can install missing agents
	defs map[string]Def

	mu       sync.Mutex
	models   map[string][]Model // as listed by the CLIs
	defaults map[string]string  // what they use when nobody chooses
	asked    time.Time
	options  map[string]bool // see hasOption
	accounts accounts
	usage    map[string]*Usage // by agent and account
	asks     map[string]*asked // the same, see RefreshUsage

	usageMu sync.Mutex             // writing usage.json
	reading map[string]*sync.Mutex // by agent, while its usage is read
	source  Source
}

// Load merges the built-in agents with config.json in home. A config entry
// overrides only the fields it sets.
func Load(home string) (*Registry, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	r := &Registry{home: home, self: self, defs: map[string]Def{}, models: map[string][]Model{}, defaults: map[string]string{}, options: map[string]bool{}, usage: map[string]*Usage{}, asks: map[string]*asked{}, reading: map[string]*sync.Mutex{}}
	for id := range usageReaders() {
		r.reading[id] = &sync.Mutex{}
	}
	r.source = Source{Has: r.hasUsage, Read: r.askUsage, Now: time.Now}
	r.loadAccounts()
	r.loadUsage()
	r.loadModels()
	for id, d := range builtin {
		r.defs[id] = d
	}
	raw, err := os.ReadFile(filepath.Join(home, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Agents map[string]json.RawMessage `json:"agents"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	for id, patch := range cfg.Agents {
		if id == Shell {
			return nil, fmt.Errorf("config.json: %q is reserved", id)
		}
		d := r.defs[id]
		if err := json.Unmarshal(patch, &d); err != nil {
			return nil, fmt.Errorf("config.json: agent %s: %w", id, err)
		}
		if d.Command == "" {
			return nil, fmt.Errorf("config.json: agent %s has no command", id)
		}
		if d.Name == "" {
			d.Name = id
		}
		if d.Command != builtin[id].Command {
			d.Package = "" // the user's own command, not ours to install
		}
		r.defs[id] = d
	}
	return r, nil
}

// Info is what clients see of an agent.
type Info struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Installed bool    `json:"installed"`
	CanAdd    bool    `json:"canInstall"` // Tengen installs it when it is first used
	CanResume bool    `json:"canResume"`
	CanLead   bool    `json:"canLead"`
	CanPlan   bool    `json:"canPlan"` // it can be kept from changing files while it plans
	Models    []Model `json:"models"`
	Default   string  `json:"default,omitempty"` // the model it uses when none is chosen, if that is known
}

func (r *Registry) List() []Info {
	out := []Info{}
	for id, d := range r.defs {
		out = append(out, Info{id, d.Name, r.find(id) != nil, d.Package != "", len(d.ResumeArgs) > 0, d.canDelegate, r.CanPlan(id), r.Models(id), r.Default(id)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Installed != out[j].Installed {
			return out[i].Installed
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns the definition of an agent.
func (r *Registry) Get(id string) Def { return r.defs[id] }

// find returns the start of the command line of an installed agent. The
// user's own installation wins over one made by Tengen.
func (r *Registry) find(id string) []string {
	d := r.defs[id]
	if argv := tools.Command(r.home, d.Command); argv != nil {
		return argv
	}
	return tools.Find(r.home, id, d.Command)
}

// Program returns the start of the command line of an installed agent, or nil.
func (r *Registry) Program(id string) []string {
	argv := r.find(id)
	if id == "codex" && argv != nil && r.defs[id].Command == builtin[id].Command && r.hasOption(argv, "--no-daemon") {
		// Its shared background server keeps a conversation open with the old
		// settings, and drops the message it is reopened with.
		// It takes long texts that arrive quickly for a paste, and the Enter after
		// them for a part of it.
		argv = append(argv[:len(argv):len(argv)], "--no-daemon", "-c", "disable_paste_burst=true")
	}
	return argv
}

// Check fails when an agent is unknown, or missing and not installable.
func (r *Registry) Check(id string) error {
	if id == Shell {
		return nil
	}
	d, ok := r.defs[id]
	if !ok {
		return fmt.Errorf("unknown agent %q", id)
	}
	if r.find(id) == nil && d.Package == "" {
		return fmt.Errorf("%s is not installed (%q not found in PATH)", d.Name, d.Command)
	}
	return nil
}

func (r *Registry) CanResume(id string) bool { return len(r.defs[id].ResumeArgs) > 0 }

// CanPlan is true for agents that can be kept from changing files.
func (r *Registry) CanPlan(id string) bool {
	return len(r.defs[id].PlanArgs) > 0 || id == "antigravity"
}

// PicksSession is true when a new conversation gets its id from us.
func (r *Registry) PicksSession(id string) bool { return len(r.defs[id].SessionArgs) > 0 }

// Agents have subagents built in, but Codex only uses them when the user asks,
// and Claude Code rarely does otherwise. The note is in the language of the
// task, or the answer might come in the other one.
const (
	noteEN = "\n\nYou may use sub-agents: delegate independent parts of this task to your own sub-agents and run them in parallel, then check their work and give one final answer. Skip this when the task is simple."
	noteZH = "\n\n你可以使用子代理（sub-agents）：把相互独立的部分委托给你自己的子代理并行处理，再由你检查并汇总成一个最终答复。任务简单时不必使用。"
)

// The same for handing parts to other models.
const (
	othersEN = "\n\nYou may also hand suitable parts to agents of other models with the \"delegate\" tool of the \"tengen\" MCP server. They work in this same folder and see none of this conversation, so describe the part completely. Check what they return and give one final answer. Skip this when it does not help."
	shellEN  = "\n\nYou may also hand suitable parts to agents of other models with the shell command: tengen delegate codex 'the task' (or claude instead of codex). Only if the user names a model, put it before the agent: --model <model>. It prints the answer when that agent is done, which can take many minutes. They work in this same folder and see none of this conversation, so describe the part completely. Check what they return and give one final answer. Skip this when it does not help."
	shellZH  = "\n\n你也可以用命令行把合适的部分交给其他模型的 agent：tengen delegate codex '任务内容'（也可以把 codex 换成 claude）。只有用户点名某个型号时，才在 agent 前面加上 --model <型号>。它做完后命令会打印结果，可能要等很多分钟。它们在同一个文件夹里工作，但看不到这段对话，所以要把任务写完整。请核对它们的结果，再给出一个最终答复。没有帮助时不必使用。"
	othersZH = "\n\n你也可以用 tengen 这个 MCP 服务的 delegate 工具，把合适的部分交给其他模型的 agent。它们在同一个文件夹里工作，但看不到这段对话，所以要把任务写完整。请核对它们的结果，再给出一个最终答复。没有帮助时不必使用。"
)

// The request of a user who wants to see a plan first.
const (
	planEN = "\n\nMake a plan first and stop there: look around as much as you need, but do not change files or run commands that change anything. Answer with a short, concrete plan: the steps, which files they touch, how the result will be checked, and what I should decide. Start only after I approve it."
	planZH = "\n\n先只做计划，做完计划就停下：需要的都可以看，但不要改动任何文件，也不要运行会改变东西的命令。请用一份简短、具体的计划作为回答：有哪些步骤、会动哪些文件、怎么检查结果，以及需要我决定什么。等我同意后再动手。"
)

func withNotes(o Start) string {
	if o.Role != "" {
		return o.Prompt + roleNote(o) + projectNote(o) + pastNote(o)
	}
	han := strings.IndexFunc(o.Prompt, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
	prompt := o.Prompt
	add := func(on bool, en, zh string) {
		if on && han {
			prompt += zh
		} else if on {
			prompt += en
		}
	}
	add(o.Subagents, noteEN, noteZH)
	if o.Agent == "antigravity" {
		add(o.Delegate, shellEN, shellZH)
	} else {
		add(o.Delegate, othersEN, othersZH)
	}
	add(o.Planning, planEN, planZH)
	return prompt + projectNote(o) + pastNote(o)
}

// WithoutNote returns the task as the user wrote it.
func WithoutNote(prompt string) string {
	for _, head := range roleHeads {
		prompt, _, _ = strings.Cut(prompt, "\n\n"+head)
	}
	for _, note := range []string{planEN, planZH, shellEN, shellZH, othersEN, othersZH, noteEN, noteZH} {
		prompt = strings.TrimSuffix(prompt, note)
		prompt = strings.TrimSuffix(prompt, strings.ReplaceAll(note, "tengen", "narwhal")) // our name in older conversations
	}
	return prompt
}

// Start is one way to run an agent.
type Start struct {
	Agent, Prompt, Session string
	Resume                 bool     // reopen the conversation, then ask Prompt if there is one
	Worktree               bool     // not the main checkout
	Subagents              bool     // tell the agent it may use its own subagents
	Delegate               bool     // tell the agent it may use other models
	Extra                  []string // from Connect
	Model                  string
	Role                   string // Lead or Helper in a team
	Team                   []store.Member
	Context                string   // what a helper is told about the task as a whole
	Check, AskFirst        string   // of the project, see store.Repo
	Dirs                   []string // other folders in which it may work
	Repos                  []Repo   // of the task, if there are several
	Past                   string   // what was done in the project before
	Usage                  string   // of the plans of the team, see TeamUsage
	PlanFirst              bool
	Agreed                 bool   // the user has approved a plan already
	Remote                 bool   // the repository is somewhere else too, such as on GitHub
	Models                 string // among which the lead chooses, see Choices
	Records                bool   // the lead writes in the record of the project
	Planning               bool   // only make a plan
	Planned                bool   // the conversation was started or continued as a plan before
}

// RunCommand is the hidden command that installs an agent and becomes it.
const RunCommand = "run-agent"

// Argv builds the command line.
func (r *Registry) Argv(o Start) ([]string, error) {
	id := o.Agent
	if id == Shell {
		if runtime.GOOS == "windows" {
			return []string{"powershell.exe", "-NoLogo"}, nil
		}
		sh := os.Getenv("SHELL")
		if sh == "" {
			sh = "/bin/sh"
		}
		return []string{sh, "-l"}, nil
	}
	if err := r.Check(id); err != nil {
		return nil, err
	}
	d := r.defs[id]
	argv := r.Program(id)
	if argv == nil {
		argv = []string{r.self, RunCommand, id}
	}
	argv = append(argv, d.Args...)
	if o.Planning {
		argv = append(argv, d.PlanArgs...)
	} else if o.Worktree {
		argv = append(argv, d.AutoArgs...)
	}
	if o.Planned && !o.Planning && o.Resume {
		argv = append(argv, d.WorkArgs...)
	}
	argv = append(argv, o.Extra...)
	if len(o.Dirs) > 0 && !d.canDelegate {
		return nil, fmt.Errorf("%s can work in one folder only", d.Name)
	}
	if id == "codex" && o.Resume && len(o.Dirs) > 0 { // it does not take the option then
		roots, err := json.Marshal(append(writableRoots(), o.Dirs...))
		if err != nil {
			return nil, err
		}
		argv = append(argv, "-c", "sandbox_workspace_write.writable_roots="+string(roots))
	} else {
		for _, dir := range o.Dirs {
			argv = append(argv, "--add-dir="+dir) // in one word, because Claude Code takes all words after it
		}
	}
	if o.Model != "" {
		if err := r.CheckModel(id, o.Model); err != nil {
			return nil, err
		}
		for _, a := range d.ModelArgs {
			argv = append(argv, strings.ReplaceAll(a, "{model}", o.Model))
		}
	}
	prompt := o.Prompt
	if d.Reports {
		prompt = withNotes(o)
	}
	add := func(args []string) {
		for _, a := range args {
			switch a {
			case "{prompt}":
				a = prompt
			case "{session}":
				a = o.Session
			}
			argv = append(argv, a)
		}
	}
	if o.Resume {
		if len(d.ResumeArgs) == 0 {
			return nil, fmt.Errorf("%s cannot resume a conversation here", d.Name)
		}
		add(d.ResumeArgs)
	} else {
		add(d.SessionArgs)
	}
	if o.Prompt != "" {
		if len(d.PromptArgs) == 0 {
			return nil, fmt.Errorf("agent %s has no promptArgs, so it cannot start with a task", id)
		}
		add(d.PromptArgs)
	}
	return argv, nil
}

var (
	rootsLine = regexp.MustCompile(`(?s)\[sandbox_workspace_write\][^\[]*?writable_roots\s*=\s*\[(.*?)\]`)
	quoted    = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'[^']*'`)
)

// writableRoots are the folders that the user lets Codex write to anyway. What
// is said on the command line takes the place of them.
func writableRoots() (out []string) {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, _ := os.UserHomeDir()
		home = filepath.Join(user, ".codex")
	}
	raw, _ := os.ReadFile(filepath.Join(home, "config.toml"))
	m := rootsLine.FindSubmatch(raw)
	if m == nil {
		return nil
	}
	for _, q := range quoted.FindAllString(string(m[1]), -1) {
		s := q[1 : len(q)-1]
		if q[0] == '"' {
			if json.Unmarshal([]byte(q), &s) != nil {
				continue
			}
		}
		out = append(out, s)
	}
	return
}

// hasOption tells whether a CLI knows an option that only newer versions have.
func (r *Registry) hasOption(argv []string, option string) bool {
	info, err := os.Stat(argv[len(argv)-1])
	if len(argv) == 1 && err != nil { // a bare name from PATH
		if path, e := exec.LookPath(argv[0]); e == nil {
			info, err = os.Stat(path)
		}
	}
	if err != nil {
		return false
	}
	key := fmt.Sprint(argv, option, info.ModTime().UnixNano())
	r.mu.Lock()
	known, ok := r.options[key]
	r.mu.Unlock()
	if ok {
		return known
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], append(argv[1:len(argv):len(argv)], "--help")...)
	cmd.WaitDelay = time.Second
	out, _ := cmd.Output()
	known = strings.Contains(string(out), option)
	r.mu.Lock()
	r.options[key] = known
	r.mu.Unlock()
	return known
}

// NewSession returns a random UUID (version 4).
func NewSession() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
