package cli

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"tengen/internal/server"
)

// progressEvery keeps clients from giving up on a call that takes long.
var progressEvery = 15 * time.Second

type rpc struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// cmdDelegate and cmdTeam are for agents that cannot use the MCP server.
func cmdDelegate(c *client, args []string) error {
	fl := flag.NewFlagSet("delegate", flag.ContinueOnError)
	model := fl.String("model", "", "")
	if err := fl.Parse(args); err != nil || fl.NArg() < 2 {
		return errors.New(`usage: tengen delegate [--model M] <agent> "task"`)
	}
	return c.tool("delegate", server.ToolArgs{Agent: fl.Arg(0), Model: *model, Task: strings.Join(fl.Args()[1:], " ")})
}

const teamUsage = `usage, for agents that work in a team:
  tengen team plan --parts "one line for each helper" "how large the task is"
                                                          propose helpers to the user, or more of them
  tengen team brief --done-when "conditions" "what everybody has to know"
  tengen team brief [--helper H] [--part N]              read where the task stands, or all that H handed over
  tengen team look <page> ["script"]                     see index.html or http://localhost:3000 in pictures,
                                                          after a script has pressed or measured something
  tengen team start --part N [--after H,H] "task"        as agreed in the plan
  tengen team start [--name N] [--model M --why W] [--after H,H] [--repo R] <agent> "task"
  tengen team wait                                       for news from helpers
  tengen team message [--model M --why W] <helper> "text" answer it, tell it something while it works, or ask for more
  tengen team stop <helper> "why"                        end its work, its files stay
  tengen team merge <helper>                             take over its files
  tengen team decide <helper> allow|deny|user ["why"]    about a permission it asks for
  tengen team record --title "what changed" "what later conversations need"
                                                         the entry about this task in the record of the project
  tengen team ask "question"                             ask your lead`

func cmdTeam(c *client, args []string) error {
	usage := errors.New(teamUsage)
	if len(args) == 0 {
		return usage
	}
	name, rest := args[0], args[1:]
	var a server.ToolArgs
	switch {
	case name == "plan" && len(rest) > 0:
		fl := flag.NewFlagSet("plan", flag.ContinueOnError)
		fl.StringVar(&a.Parts, "parts", "", "")
		if err := fl.Parse(rest); err != nil {
			return usage
		}
		a.Plan = strings.Join(fl.Args(), " ")
	case name == "start":
		fl := flag.NewFlagSet("start", flag.ContinueOnError)
		fl.StringVar(&a.Name, "name", "", "")
		fl.StringVar(&a.Model, "model", "", "")
		fl.StringVar(&a.After, "after", "", "")
		fl.StringVar(&a.Repo, "repo", "", "")
		fl.StringVar(&a.Why, "why", "", "")
		fl.StringVar(&a.Part, "part", "", "")
		fl.StringVar(&a.Agent, "agent", "", "")
		if err := fl.Parse(rest); err != nil || fl.NArg() < 1 {
			return usage
		}
		if a.Part != "" && fl.NArg() == 1 {
			a.Task = fl.Arg(0)
			break
		}
		if fl.NArg() < 2 {
			return usage
		}
		a.Agent, a.Task = fl.Arg(0), strings.Join(fl.Args()[1:], " ")
	case name == "wait" && len(rest) == 0:
	case name == "brief" || name == "brief_helpers":
		fl := flag.NewFlagSet("brief", flag.ContinueOnError)
		fl.StringVar(&a.DoneWhen, "done-when", "", "")
		fl.StringVar(&a.Helper, "helper", "", "")
		fl.StringVar(&a.Part, "part", "", "")
		if err := fl.Parse(rest); err != nil {
			return usage
		}
		a.Brief = strings.Join(fl.Args(), " ")
	case name == "look" && (len(rest) == 1 || len(rest) == 2):
		a.Page, a.Script = rest[0], strings.Join(rest[1:], "")
	case name == "message":
		fl := flag.NewFlagSet("message", flag.ContinueOnError)
		fl.StringVar(&a.Model, "model", "", "")
		fl.StringVar(&a.Why, "why", "", "")
		if err := fl.Parse(rest); err != nil || fl.NArg() < 2 {
			return usage
		}
		a.Helper, a.Message = fl.Arg(0), strings.Join(fl.Args()[1:], " ")
	case name == "stop" && len(rest) > 0:
		a.Helper, a.Reason = rest[0], strings.Join(rest[1:], " ")
	case name == "merge" && len(rest) == 1:
		a.Helper = rest[0]
	case name == "decide" && len(rest) > 1:
		a.Helper, a.Decision, a.Reason = rest[0], rest[1], strings.Join(rest[2:], " ")
	case name == "record":
		fl := flag.NewFlagSet("record", flag.ContinueOnError)
		fl.StringVar(&a.Title, "title", "", "")
		if err := fl.Parse(rest); err != nil || fl.NArg() == 0 {
			return usage
		}
		a.Record = strings.Join(fl.Args(), " ")
	case name == "ask" && len(rest) > 0:
		name, a.Question = "ask_lead", strings.Join(rest, " ")
	default:
		return usage
	}
	return c.tool(name, a)
}

func (c *client) tool(name string, a server.ToolArgs) error {
	if os.Getenv("TENGEN_TERMINAL_ID") == "" {
		return errors.New("only agents in a Tengen task can use this")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	go func() { // CLIs end commands that stay silent for minutes
		for range time.Tick(time.Minute) {
			fmt.Fprintln(os.Stderr, "still waiting…")
		}
	}()
	var out server.Reply
	if err := c.callFor(ctx, "POST", toolsPath()+"/"+name, a, &out); err != nil {
		return err
	}
	fmt.Println(out.Text)
	if len(out.Files) > 0 {
		fmt.Println("\nThe pictures. Open each of them with the tool that shows you files:\n" + strings.Join(out.Files, "\n"))
	}
	return nil
}

// serveMCP is an MCP server on stdin and stdout. Its tools are those that the
// daemon offers to the agent in this terminal.
func serveMCP(in io.Reader, out io.Writer) error {
	var mu sync.Mutex
	write := func(v map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		v["jsonrpc"] = "2.0"
		json.NewEncoder(out).Encode(v)
	}
	all, stop := context.WithCancel(context.Background())
	var calls sync.WaitGroup
	defer calls.Wait()
	defer stop() // the client is gone, so nobody waits for the answers
	running := map[string]context.CancelFunc{}

	lines := bufio.NewReader(in)
	for {
		line, err := lines.ReadBytes('\n')
		var m rpc
		if len(line) > 0 && json.Unmarshal(line, &m) == nil {
			switch {
			case m.Method == "notifications/cancelled":
				var p struct {
					RequestID json.RawMessage `json:"requestId"`
				}
				json.Unmarshal(m.Params, &p)
				mu.Lock()
				if cancel := running[string(p.RequestID)]; cancel != nil {
					cancel()
				}
				mu.Unlock()
			case m.Method == "" || len(m.ID) == 0: // an answer or another notification
			case m.Method == "tools/call":
				ctx, cancel := context.WithCancel(all)
				key := string(m.ID)
				mu.Lock()
				running[key] = cancel
				mu.Unlock()
				calls.Go(func() {
					result := callTool(ctx, m.Params, write)
					mu.Lock()
					delete(running, key)
					mu.Unlock()
					if ctx.Err() == nil {
						write(map[string]any{"id": m.ID, "result": result})
					}
					cancel()
				})
			default:
				result, code, err := answer(m)
				if err != nil {
					write(map[string]any{"id": m.ID, "error": map[string]any{"code": code, "message": err.Error()}})
				} else {
					write(map[string]any{"id": m.ID, "result": result})
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func answer(m rpc) (any, int, error) {
	switch m.Method {
	case "initialize":
		var p struct{ ProtocolVersion string }
		json.Unmarshal(m.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		return map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": struct{}{}},
			"serverInfo": map[string]string{"name": "tengen", "version": "1"}}, 0, nil
	case "ping":
		return struct{}{}, 0, nil
	case "tools/list":
		tools, err := listTools()
		return map[string]any{"tools": tools}, -32603, err
	}
	return nil, -32601, fmt.Errorf("unknown method %s", m.Method)
}

// listTools asks the daemon, which knows the part of this agent in the task.
func listTools() ([]any, error) {
	c, err := connect()
	if err != nil {
		return nil, err
	}
	var list []server.Tool
	if err := c.call("GET", toolsPath(), nil, &list); err != nil {
		return nil, err
	}
	out := []any{}
	for _, t := range list {
		out = append(out, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema,
			"_meta": map[string]any{"anthropic/alwaysLoad": true}}) // Claude Code hides rarely used tools behind a search
	}
	return out, nil
}

func toolsPath() string { return "/api/terminals/" + os.Getenv("TENGEN_TERMINAL_ID") + "/tools" }

func callTool(ctx context.Context, params json.RawMessage, write func(map[string]any)) any {
	text := func(s string, failed bool) any {
		return map[string]any{"content": []any{map[string]string{"type": "text", "text": s}}, "isError": failed}
	}
	var p struct {
		Name      string
		Arguments server.ToolArgs
		Meta      struct{ ProgressToken json.RawMessage } `json:"_meta"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return text("invalid arguments: "+err.Error(), true)
	}
	c, err := connect()
	if err != nil {
		return text(err.Error(), true)
	}
	if token := p.Meta.ProgressToken; len(token) > 0 && string(token) != "null" {
		done := make(chan struct{})
		defer close(done)
		go func() {
			for n := 1; ; n++ {
				select {
				case <-done:
					return
				case <-time.After(progressEvery):
					write(map[string]any{"method": "notifications/progress", "params": map[string]any{"progressToken": token, "progress": n, "message": "still waiting"}})
				}
			}
		}()
	}
	var out server.Reply
	err = c.callFor(ctx, "POST", toolsPath()+"/"+url.PathEscape(p.Name), p.Arguments, &out)
	if err != nil {
		return text(err.Error(), true)
	}
	content := []any{map[string]string{"type": "text", "text": out.Text}}
	for _, f := range out.Files {
		if data, err := os.ReadFile(f); err == nil {
			content = append(content, map[string]string{"type": "image", "data": base64.StdEncoding.EncodeToString(data), "mimeType": "image/jpeg"})
		}
	}
	return map[string]any{"content": content, "isError": false}
}
