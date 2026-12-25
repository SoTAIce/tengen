package result

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// codexBase is where the beginning of a conversation of Codex is that goes on
// from another one, or from an earlier place in itself.
type codexBase struct {
	Thread string `json:"thread_id"`
	End    int64  `json:"end_byte_offset"`
}

// parseCodex reads a transcript together with what it goes on from.
func parseCodex(dir, path string) ([]Turn, error) {
	var in []io.Reader
	for limit, depth := int64(-1), 0; path != "" && depth < 50; depth++ {
		f, err := os.Open(path)
		if err != nil {
			if len(in) > 0 {
				break // the rest of it can still be read
			}
			return nil, err
		}
		defer f.Close()
		var l codexLine
		first, _ := bufio.NewReader(f).ReadBytes('\n')
		json.Unmarshal(first, &l)
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		var part io.Reader = f
		if limit >= 0 {
			part = io.LimitReader(f, limit)
		}
		in, path = append([]io.Reader{part}, in...), ""
		if b := l.Payload.Base; b != nil && b.Thread != "" {
			path, limit = codexFile(dir, b.Thread), b.End
		}
	}
	return parseReader(io.MultiReader(in...), codex)
}

func codexFile(dir, id string) (found string) {
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, id+".jsonl") {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	return
}

// ForkClaude writes a conversation of Claude Code up to a request down again
// under a new id. The old one stays as it is.
func ForkClaude(session, before, as string) error {
	paths, err := filepath.Glob(filepath.Join(configDir("CLAUDE_CONFIG_DIR", ".claude"), "projects", "*", session+".jsonl"))
	if err != nil || len(paths) == 0 || session == "" {
		return errors.Join(err, errors.New("its conversation is not there any more"))
	}
	f, err := os.Open(paths[0])
	if err != nil {
		return err
	}
	defer f.Close()
	type line struct {
		uuid  string
		raw   map[string]json.RawMessage
		calls []string // tools that it starts
		done  []string // tools of which it has the result
	}
	var all []line
	var way path
	in := bufio.NewReaderSize(f, 1<<16)
	for err == nil {
		var text []byte
		if text, err = in.ReadBytes('\n'); err != nil {
			break
		}
		var l struct {
			UUID, ParentUUID, LogicalParentUUID string
			IsSidechain                         bool
			Message                             struct{ Content json.RawMessage }
		}
		x := line{}
		if json.Unmarshal(text, &l) != nil || l.UUID == "" || l.IsSidechain || json.Unmarshal(text, &x.raw) != nil {
			continue
		}
		var parts []struct {
			Type, ID string
			Of       string `json:"tool_use_id"`
		}
		json.Unmarshal(l.Message.Content, &parts)
		for _, p := range parts {
			switch p.Type {
			case "tool_use":
				x.calls = append(x.calls, p.ID)
			case "tool_result":
				x.done = append(x.done, p.Of)
			}
		}
		x.uuid = l.UUID
		all = append(all, x)
		if l.ParentUUID == "" {
			l.ParentUUID = l.LogicalParentUUID
		}
		way.add(l.UUID, l.ParentUUID)
	}
	if !errors.Is(err, io.EOF) {
		return err
	}
	if _, ok := way.at[before]; !ok {
		return errors.New("this request is not in its conversation any more")
	}
	if way.before[before] == "" {
		return errors.New("nothing was said before this request")
	}
	keep, _ := way.to(way.before[before])
	// Several tools can run at once. Their results follow the calls side by side,
	// and only one of them leads on.
	called := map[string]bool{}
	for _, x := range all {
		for _, id := range x.calls {
			called[id] = called[id] || keep[x.uuid]
		}
	}
	var out bytes.Buffer
	name, _ := json.Marshal(as)
	for _, x := range all {
		for _, id := range x.done {
			keep[x.uuid] = keep[x.uuid] || called[id]
		}
		if !keep[x.uuid] {
			continue
		}
		x.raw["sessionId"] = name
		text, err := json.Marshal(x.raw)
		if err != nil {
			return err
		}
		out.Write(append(text, '\n'))
	}
	target := filepath.Join(filepath.Dir(paths[0]), as)
	// What its subagents took belongs to it, and it can ask them again.
	if err := os.CopyFS(filepath.Join(target, "subagents"), os.DirFS(filepath.Join(strings.TrimSuffix(paths[0], ".jsonl"), "subagents"))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.WriteFile(target+".jsonl", out.Bytes(), 0o600)
}

// Forget removes what ForkClaude has written, if nothing came of it.
func Forget(session string) {
	paths, _ := filepath.Glob(filepath.Join(configDir("CLAUDE_CONFIG_DIR", ".claude"), "projects", "*", session+".jsonl"))
	for _, p := range paths {
		if session != "" {
			os.Remove(p)
			os.RemoveAll(strings.TrimSuffix(p, ".jsonl"))
		}
	}
}
