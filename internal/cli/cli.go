// Package cli is the tengen command.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"tengen/internal/sys"
	"text/tabwriter"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/result"
	"tengen/internal/server"
	"tengen/internal/status"
	"tengen/internal/store"
)

const usage = `Tengen runs coding agents side by side, each in its own copy of your files.

Usage:
  tengen [serve] [--listen 127.0.0.1:7420]    start the daemon and web UI
  tengen url                                  print the web UI address

  tengen repo add [path]                      register a folder or Git repository
                                               (default: here)
  tengen repo ls
  tengen repo rm <repo>

  tengen new [--agent claude:2,codex] [--name N] [--repo R] "task"
                                               one new worktree per agent
  tengen new --lead claude --team codex,antigravity "task"
                                               one agent leads, the others help
  tengen ps [--json]                          list workspaces and agent states
  tengen send <terminal> "message"            type a message into an agent
  tengen result <terminal>                    the final answer of an agent
  tengen logs <terminal>                      recent output as plain text
  tengen wait [--timeout 30m] <terminal>...   block until none is working
  tengen diff <workspace>                     changes since the worktree began
  tengen rm [--force] <workspace>             remove a worktree

  tengen delegate <agent> "task"              for agents: let another one do a part
                                               in the same folder, print its answer
  tengen team ...                             for agents that lead a team or help in one

  tengen install <agent>                      install or update claude, codex or antigravity
                                               (missing ones are installed on first use)
  tengen move [--transcripts] <folder>        put the data on another disk, with the
                                               conversations of the CLIs if you wish

IDs can be shortened to any unique prefix.
`

func Run(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "--listen") || strings.HasPrefix(args[0], "-listen") {
		return serve(args)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "serve":
		return serve(rest)
	case "move":
		return cmdMove(rest)
	case "install":
		return cmdInstall(rest)
	case agent.RunCommand:
		return runAgent(rest)
	case agent.MCPCommand:
		return serveMCP(os.Stdin, os.Stdout)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	run, ok := map[string]func(*client, []string) error{
		"url": cmdURL, "repo": cmdRepo, "new": cmdNew, "ps": cmdPs, "send": cmdSend, "result": cmdResult,
		"logs": cmdLogs, "wait": cmdWait, agent.StateCommand: cmdState, agent.DelegateCommand: cmdDelegate, agent.TeamCommand: cmdTeam, "diff": cmdDiff, "rm": cmdRm,
	}[cmd]
	if !ok {
		return fmt.Errorf("unknown command %q, see tengen help", cmd)
	}
	c, err := connect()
	if err != nil {
		return err
	}
	if err := run(c, rest); !errors.Is(err, flag.ErrHelp) {
		return err
	}
	return nil
}

type client struct{ daemonInfo }

func connect() (*client, error) {
	home, err := sys.Home()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(home, "daemon.json"))
	if err != nil {
		return nil, errors.New("the daemon is not running, start it with `tengen serve`")
	}
	c := &client{}
	return c, json.Unmarshal(raw, &c.daemonInfo)
}

func (c *client) call(method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return c.callFor(ctx, method, path, in, out)
}

func (c *client) callFor(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	// The daemon is local: never send the token through a proxy.
	hc := &http.Client{Transport: &http.Transport{Proxy: nil}}
	defer hc.CloseIdleConnections()
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the daemon: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.NewDecoder(resp.Body).Decode(&e) != nil || e.Error == "" {
			e.Error = resp.Status
		}
		return errors.New(e.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *client) state() (st server.State, err error) {
	err = c.call("GET", "/api/state", nil, &st)
	return
}

// pick finds the one item whose id starts with key.
func pick[T any](kind, key string, list []T, id func(T) string) (T, error) {
	var found []T
	for _, x := range list {
		if id(x) == key {
			return x, nil
		}
		if key != "" && strings.HasPrefix(id(x), key) {
			found = append(found, x)
		}
	}
	var zero T
	switch len(found) {
	case 0:
		return zero, fmt.Errorf("no %s %q, see tengen ps", kind, key)
	case 1:
		return found[0], nil
	}
	return zero, fmt.Errorf("%s %q is ambiguous", kind, key)
}

func pickTerminal(st server.State, key string) (server.TerminalView, error) {
	return pick("terminal", key, st.Terminals, func(t server.TerminalView) string { return t.ID })
}

func pickWorkspace(st server.State, key string) (store.Workspace, error) {
	return pick("workspace", key, st.Workspaces, func(w store.Workspace) string { return w.ID })
}

func pickRepo(st server.State, key string) (store.Repo, error) {
	for _, r := range st.Repos {
		if r.Name == key {
			return r, nil
		}
	}
	return pick("repository", key, st.Repos, func(r store.Repo) string { return r.ID })
}

func cmdURL(c *client, _ []string) error {
	fmt.Println(c.link())
	return nil
}

func (c *client) addRepo(dir string) (repo store.Repo, err error) {
	if dir, err = filepath.Abs(dir); err == nil {
		err = c.call("POST", "/api/repos", map[string]string{"path": dir}, &repo)
	}
	return
}

func cmdRepo(c *client, args []string) error {
	if len(args) == 0 {
		args = []string{"ls"}
	}
	switch {
	case args[0] == "add" && len(args) <= 2:
		dir := "."
		if len(args) == 2 {
			dir = args[1]
		}
		repo, err := c.addRepo(dir)
		if err == nil {
			fmt.Printf("%s  %s  %s (base %s)\n", repo.ID, repo.Name, repo.Path, repo.BaseBranch)
		}
		return err
	case args[0] == "ls":
		st, err := c.state()
		for _, r := range st.Repos {
			fmt.Printf("%s  %s  %s (base %s)\n", r.ID, r.Name, r.Path, r.BaseBranch)
		}
		return err
	case args[0] == "rm" && len(args) == 2:
		st, err := c.state()
		if err != nil {
			return err
		}
		repo, err := pickRepo(st, args[1])
		if err != nil {
			return err
		}
		return c.call("DELETE", "/api/repos/"+repo.ID, nil, nil)
	}
	return errors.New("usage: tengen repo add [path] | ls | rm <repo>")
}

func parseAgents(spec string) ([]server.AgentCount, error) {
	var out []server.AgentCount
	for _, part := range strings.Split(spec, ",") {
		id, num, has := strings.Cut(strings.TrimSpace(part), ":")
		n := 1
		if has {
			var err error
			if n, err = strconv.Atoi(num); err != nil || n < 1 {
				return nil, fmt.Errorf("bad agent count in %q", part)
			}
		}
		if id != "" {
			out = append(out, server.AgentCount{Agent: id, Count: n})
		}
	}
	return out, nil
}

// parseMembers reads agents with an optional model: codex,claude=opus.
func parseMembers(spec string) (out []store.Member) {
	for _, part := range strings.Split(spec, ",") {
		id, model, _ := strings.Cut(strings.TrimSpace(part), "=")
		if id != "" {
			out = append(out, store.Member{Agent: id, Model: model})
		}
	}
	return
}

func cmdNew(c *client, args []string) error {
	fl := flag.NewFlagSet("new", flag.ContinueOnError)
	agents := fl.String("agent", "", "agents to start, such as claude:2,codex (default: first installed)")
	name := fl.String("name", "", "workspace name (default: from the task)")
	subagents := fl.Bool("subagents", true, "let agents split the task among their own subagents")
	delegate := fl.Bool("delegate", true, "let agents hand parts to the other installed agents")
	lead := fl.String("lead", "", "agent that splits the task among a team, such as claude or claude=opus")
	team := fl.String("team", "", "agents it may start, such as codex,claude=opus")
	levels := fl.Int("levels", 1, "with --lead: how deep helpers may have helpers of their own, up to 4")
	planFirst := fl.Bool("plan", true, "with --lead: show the plan in the web UI before anyone starts")
	decides := fl.Bool("decide", true, "with --lead: the lead decides on harmless and ordinary permissions of its helpers")
	autoModel := fl.Bool("auto-model", true, "with --lead: the lead chooses models by how hard a part is, where none is named")
	repoKey := fl.String("repo", "", "repository name or id (default: the current one)")
	with := fl.String("with", "", "other repositories it is about as well, by name or id, such as web,docs")
	if err := fl.Parse(args); err != nil {
		return err
	}
	st, err := c.state()
	if err != nil {
		return err
	}
	var repo store.Repo
	if *repoKey != "" {
		repo, err = pickRepo(st, *repoKey)
	} else {
		repo, err = c.addRepo(".") // returns the existing entry when there is one
	}
	if err != nil {
		return err
	}
	list, err := parseAgents(*agents)
	if err != nil {
		return err
	}
	req := server.NewTask{Subagents: *subagents, Delegate: *delegate, PlanFirst: *planFirst, Levels: *levels, Decides: *decides, AutoModel: *autoModel}
	if *lead != "" {
		m := parseMembers(*lead)
		if len(m) != 1 || len(list) > 0 {
			return errors.New("name one --lead, and its helpers with --team")
		}
		req.Lead, req.Team = &m[0], parseMembers(*team)
	} else if len(list) == 0 {
		if len(st.Agents) == 0 || !st.Agents[0].Installed {
			return errors.New("no agent is installed yet, name one to install it: --agent claude, codex or antigravity")
		}
		list = []server.AgentCount{{Agent: st.Agents[0].ID, Count: 1}}
	}
	req.RepoID, req.Name, req.Prompt, req.Agents = repo.ID, *name, strings.Join(fl.Args(), " "), list
	for _, key := range strings.FieldsFunc(*with, func(r rune) bool { return r == ',' }) {
		other, err := pickRepo(st, key)
		if err != nil {
			return err
		}
		req.More = append(req.More, other.ID)
	}
	var made []store.Workspace
	err = c.call("POST", "/api/workspaces", req, &made)
	if err != nil {
		return err
	}
	if st, err = c.state(); err != nil {
		return err
	}
	for _, w := range made {
		for _, t := range st.Terminals {
			if t.WorkspaceID == w.ID {
				fmt.Printf("workspace %s  terminal %s  %s  %s\n", w.ID, t.ID, t.Agent, w.Path)
			}
		}
	}
	return nil
}

func describe(t server.TerminalView) string {
	if !t.Running && t.ExitCode == nil {
		return "stopped"
	}
	if t.ExitCode != nil {
		return fmt.Sprintf("exited (%d)", *t.ExitCode)
	}
	s := string(t.Status.State)
	if t.Status.Kind != "" {
		s += " (" + t.Status.Kind + ")"
	}
	return s
}

func cmdPs(c *client, args []string) error {
	fl := flag.NewFlagSet("ps", flag.ContinueOnError)
	asJSON := fl.Bool("json", false, "print the full state as JSON")
	if err := fl.Parse(args); err != nil {
		return err
	}
	st, err := c.state()
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WORKSPACE\tTERMINAL\tAGENT\tSTATE\tBRANCH\tNAME")
	for _, w := range st.Workspaces {
		branch := w.Branch
		if w.Main {
			branch = "(main checkout)"
		}
		none := true
		for _, t := range st.Terminals {
			if t.WorkspaceID == w.ID {
				none = false
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", w.ID, t.ID, t.Agent, describe(t), branch, w.Name)
			}
		}
		if none {
			fmt.Fprintf(tw, "%s\t-\t-\t-\t%s\t%s\n", w.ID, branch, w.Name)
		}
	}
	return tw.Flush()
}

func cmdSend(c *client, args []string) error {
	if len(args) < 2 {
		return errors.New(`usage: tengen send <terminal> "message"`)
	}
	st, err := c.state()
	if err != nil {
		return err
	}
	t, err := pickTerminal(st, args[0])
	if err != nil {
		return err
	}
	return c.call("POST", "/api/terminals/"+t.ID+"/send", map[string]string{"text": strings.Join(args[1:], " ")}, nil)
}

func cmdResult(c *client, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: tengen result <terminal>")
	}
	st, err := c.state()
	if err != nil {
		return err
	}
	t, err := pickTerminal(st, args[0])
	if err != nil {
		return err
	}
	var turns []result.Turn
	if err := c.call("GET", "/api/terminals/"+t.ID+"/result", nil, &turns); err != nil {
		return err
	}
	if len(turns) == 0 || turns[len(turns)-1].Answer == "" {
		return fmt.Errorf("no answer yet, the agent is %s", describe(t))
	}
	fmt.Println(turns[len(turns)-1].Answer)
	return nil
}

func cmdLogs(c *client, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: tengen logs <terminal>")
	}
	st, err := c.state()
	if err != nil {
		return err
	}
	t, err := pickTerminal(st, args[0])
	if err != nil {
		return err
	}
	var out struct{ Text string }
	if err := c.call("GET", "/api/terminals/"+t.ID+"/output", nil, &out); err != nil {
		return err
	}
	fmt.Println(strings.TrimRight(out.Text, "\n"))
	return nil
}

func cmdWait(c *client, args []string) error {
	fl := flag.NewFlagSet("wait", flag.ContinueOnError)
	timeout := fl.Duration("timeout", 30*time.Minute, "give up after this long")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() == 0 {
		return errors.New("usage: tengen wait [--timeout 30m] <terminal>...")
	}
	deadline := time.Now().Add(*timeout)
	for {
		st, err := c.state()
		if err != nil {
			return err
		}
		busy, lines := false, []string{}
		for _, key := range fl.Args() {
			t, err := pickTerminal(st, key)
			if err != nil {
				return err
			}
			// Agents start out idle for a moment before they pick up their task.
			fresh := t.Prompt != "" && t.Status.State == status.Idle && time.Since(t.CreatedAt) < 20*time.Second
			busy = busy || t.Running && (t.Status.State == status.Working || fresh)
			lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s  %s  %s", t.ID, describe(t), t.Status.Msg)))
		}
		if !busy {
			fmt.Println(strings.Join(lines, "\n"))
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("timed out, still working:\n" + strings.Join(lines, "\n"))
		}
		time.Sleep(time.Second)
	}
}

func cmdDiff(c *client, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: tengen diff <workspace>")
	}
	st, err := c.state()
	if err != nil {
		return err
	}
	w, err := pickWorkspace(st, args[0])
	if err != nil {
		return err
	}
	var d gitx.DiffResult
	if err := c.call("GET", "/api/workspaces/"+w.ID+"/diff", nil, &d); err != nil {
		return err
	}
	for _, f := range d.Files {
		fmt.Printf("=== %s (%s, +%d -%d)\n", f.Path, f.Status, f.Added, f.Removed)
		for _, h := range f.Hunks {
			fmt.Println(h.Header)
			for _, l := range h.Lines {
				fmt.Println(l.Op + l.Text)
			}
		}
		if f.Truncated {
			fmt.Println("… truncated")
		}
	}
	return nil
}

func cmdRm(c *client, args []string) error {
	fl := flag.NewFlagSet("rm", flag.ContinueOnError)
	force := fl.Bool("force", false, "discard uncommitted changes")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() != 1 {
		return errors.New("usage: tengen rm [--force] <workspace>")
	}
	st, err := c.state()
	if err != nil {
		return err
	}
	w, err := pickWorkspace(st, fl.Arg(0))
	if err != nil {
		return err
	}
	path := "/api/workspaces/" + w.ID
	if *force {
		path += "?force=1"
	}
	var out struct{ KeptBranch bool }
	if err := c.call("DELETE", path, nil, &out); err != nil {
		return err
	}
	if out.KeptBranch {
		fmt.Printf("removed; branch %s was kept because it has unmerged commits\n", w.Branch)
	}
	return nil
}
