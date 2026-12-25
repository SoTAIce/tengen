package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// CompactArgs let the conversation be replaced by a summary once it is as long
// as that many tokens.
func (r *Registry) CompactArgs(id string, at int) []string {
	switch n := strconv.Itoa(at); {
	case at <= 0:
	case id == "claude":
		return []string{"--autocompact", n}
	case id == "codex":
		return []string{"-c", "model_auto_compact_token_limit=" + n}
	}
	return nil
}

// CanCompactAt tells whether the user can choose when that happens.
func (r *Registry) CanCompactAt(id string) bool { return id == "claude" || id == "codex" }

// EffortArgs let an agent think as much as that. The choice holds for its own
// conversation, while the command of a CLI for it would change it for all.
func (r *Registry) EffortArgs(id, effort string) []string {
	switch {
	case effort == "":
	case id == "claude":
		return []string{"--effort", effort}
	case id == "codex":
		return []string{"-c", `model_reasoning_effort="` + effort + `"`}
	}
	return nil
}

// Efforts are what the user can choose from, from little to much.
func (r *Registry) Efforts(id string) []string {
	switch id {
	case "claude":
		return []string{"low", "medium", "high", "xhigh", "max"}
	case "codex":
		return []string{"low", "medium", "high", "xhigh"}
	}
	return nil
}

var command = regexp.MustCompile(`^/[a-z][a-z-]*(\s|$)`)

// IsCommand tells whether a message is a command for the CLI, like /review, and
// not the path of a file.
func IsCommand(text string) bool { return command.MatchString(strings.TrimSpace(text)) }

// TypedOnly is true for agents that take a command for an ordinary message when
// it is given to them at the start.
func (r *Registry) TypedOnly(id string) bool { return id == "codex" }

// Window tells how many tokens a model of Claude Code can have before it, and at
// how many the CLI makes a summary. Others report that themselves.
func (r *Registry) Window(id, model, account string) (room, at int) {
	if id != "claude" {
		return 0, 0
	}
	model = strings.ToLower(model)
	long := strings.HasSuffix(model, "[1m]")
	name, _, _ := strings.Cut(model, "[")
	room = 200_000
	on := func(s string) bool { return s == "1" || strings.EqualFold(s, "true") }
	if native := longClaude(name); (native || long) && !on(os.Getenv("CLAUDE_CODE_DISABLE_1M_CONTEXT")) {
		if room, at = 1_000_000, 1_000_000; native {
			at = 400_000
		}
	} else {
		at = room
	}
	set := struct {
		All    int `json:"autoCompactWindow"`
		Models map[string]struct {
			At int `json:"autoCompactWindow"`
		} `json:"modelSettings"`
	}{}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil && json.Unmarshal(raw, &set) == nil {
		if n := set.All; n > 0 {
			at = min(n, room)
		}
		if n := set.Models[name].At; n > 0 {
			at = min(n, room)
		}
	}
	return
}

var longName = regexp.MustCompile(`(opus|sonnet|haiku|fable|mythos)(?:-(\d+)(?:-(\d{1,2}))?)?(?:$|-|@)`)

// longClaude is true for models that have a million tokens without being asked.
func longClaude(model string) bool {
	m := longName.FindStringSubmatch(model)
	if m == nil {
		return model == "" || model == "default" || model == "best"
	}
	major, _ := strconv.Atoi(m[2])
	minor, _ := strconv.Atoi(m[3])
	if m[2] == "" { // the newest
		major = 99
	}
	switch v := major*100 + minor; m[1] {
	case "opus":
		return v >= 407
	case "sonnet":
		return v >= 500
	case "haiku":
		return v >= 505
	}
	return true
}

const asideNote = "[Tengen] This is a question beside the work. Answer it briefly, in its language, from what you know by now; you may look at files, but change nothing and do not go on with the work.\n\n"

// CodexAside asks a copy of a conversation that is not kept, while the
// conversation itself goes on. What Codex offers for this in its terminal would
// make it say that its work is done.
func (r *Registry) CodexAside(ctx context.Context, session, model, dir string, env []string, question string) (string, error) {
	argv := r.find("codex")
	if argv == nil {
		return "", errors.New("codex is not installed")
	}
	args := []string{"exec", "fork", session, "--ephemeral", "--json", "--skip-git-repo-check",
		"-c", `sandbox_mode="read-only"`, "-c", `approval_policy="never"`}
	if model != "" {
		args = append(args, "--model", model)
	}
	args = append(args, "-") // the question comes from its input, where nothing has to be quoted
	cmd := exec.CommandContext(ctx, argv[0], append(argv[1:len(argv):len(argv)], args...)...)
	var failed bytes.Buffer
	cmd.Dir, cmd.Env, cmd.WaitDelay, cmd.Stderr = dir, env, time.Second, &failed
	cmd.Stdin = strings.NewReader(asideNote + question)
	out, err := output(cmd)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	answer, why := codexSaid(out)
	if answer != "" && why == "" {
		return answer, nil
	}
	if why == "" && err != nil {
		lines := strings.Split(strings.TrimSpace(failed.String()), "\n")
		why = strings.TrimPrefix(lines[len(lines)-1], "error: ")
		if strings.Contains(failed.String(), "unexpected argument") || strings.Contains(failed.String(), "unrecognized") {
			why = "this version of Codex cannot answer beside its work, update it"
		}
	}
	if why == "" {
		why = "it ended without an answer"
	}
	return "", errors.New(why)
}

// codexSaid reads the events of codex exec --json.
func codexSaid(out []byte) (answer, failed string) {
	for _, line := range bytes.Split(out, []byte("\n")) {
		var e struct {
			Type  string
			Item  struct{ Type, Text string }
			Error struct{ Message string }
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch {
		case e.Type == "item.completed" && e.Item.Type == "agent_message":
			answer = strings.TrimSpace(e.Item.Text)
		case e.Type == "turn.failed":
			failed = e.Error.Message
		}
	}
	return
}
