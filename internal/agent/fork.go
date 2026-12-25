package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// ForkCodex makes a new conversation with all that was said in another one
// before a request, and returns its id. This asks no model. after is the request
// that came right before it: Codex does not know where a review began, which its
// own command starts, but it knows where the one before ended.
func (r *Registry) ForkCodex(ctx context.Context, session, before, after, dir string, env []string) (string, error) {
	id, err := r.forkCodex(ctx, session, "beforeTurnId", before, dir, env)
	if err != nil && after != "" && strings.Contains(err.Error(), "start boundary") {
		return r.forkCodex(ctx, session, "lastTurnId", after, dir, env)
	}
	return id, err
}

func (r *Registry) forkCodex(ctx context.Context, session, where, turn, dir string, env []string) (string, error) {
	argv := r.find("codex")
	if argv == nil {
		return "", errors.New("codex is not installed")
	}
	fork, err := json.Marshal(map[string]any{"id": 2, "method": "thread/fork", "params": map[string]any{
		"threadId": session, where: turn, "excludeTurns": true, "cwd": dir}})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], append(argv[1:len(argv):len(argv)], "app-server")...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, time.Second
	out, err := converse(cmd, usageReader{lines: []string{
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"tengen","title":"Tengen","version":"1"},"capabilities":{"experimentalApi":true}}}`,
		`{"method":"initialized"}`, string(fork)}, done: hasID("2")})
	if err != nil {
		return "", err
	}
	id, why := "", ""
	eachLine(out, func(line []byte) {
		var l struct {
			ID     json.RawMessage
			Error  struct{ Message string }
			Result struct{ Thread struct{ ID string } }
		}
		if json.Unmarshal(line, &l) == nil && strings.Trim(string(l.ID), `"`) == "2" {
			id, why = l.Result.Thread.ID, l.Error.Message
		}
	})
	if id == "" || id == session {
		if why == "" || strings.Contains(why, "unknown variant") || strings.Contains(why, "TurnId") {
			why = "this version of Codex cannot go back to an earlier message, update it"
		}
		return "", errors.New(why)
	}
	return id, nil
}
