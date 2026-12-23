// Package status reads what a program says about itself in its terminal stream.
//
// The main channel is the Program Status Protocol (OSC 7501): coding agents
// report idle/working/blocked/done/error with escape sequences, so one parser
// covers every agent that speaks it and no per-agent hooks are needed.
package status

import (
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type State string

const (
	Idle    State = "idle"
	Working State = "working"
	Blocked State = "blocked"
	Done    State = "done"
	Error   State = "error"
)

// QueryReply is what a terminal answers to a program that probes for support.
const QueryReply = "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\"

const (
	maxBody    = 4087 // the whole sequence is capped at 4096 bytes
	maxRecords = 256
)

// Report is one OSC 7501 record update. An empty ID addresses the program itself.
type Report struct {
	ID       string
	State    State
	Clear    bool
	Kind     string
	Progress int // -1 when absent
	Msg      string
}

var (
	valueRE   = regexp.MustCompile(`^[A-Za-z0-9_.,+/=-]*$`)
	segmentRE = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,32}$`)
)

// ParseBody parses the text between "OSC 7501;" and its terminator.
// ok is false when the report must be ignored as a whole.
func ParseBody(body string) (r Report, query, ok bool) {
	if len(body) > maxBody {
		return r, false, false
	}
	if strings.TrimSpace(body) == "?" {
		return r, true, true
	}
	r.Progress = -1
	var state, kind, progress string
	for _, pair := range strings.Split(body, ":") {
		key, value, found := strings.Cut(pair, "=")
		if !found {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if key == "id" && !validID(value) {
			return r, false, false
		}
		if !valueRE.MatchString(value) {
			continue
		}
		switch key {
		case "state":
			state = value
		case "kind":
			kind = value
		case "progress":
			progress = value
		case "id":
			r.ID = value
		case "msg", "title":
			text, valid := decodeText(value)
			if !valid {
				return r, false, false
			}
			if key == "msg" {
				r.Msg = text
			}
		}
	}
	switch s := State(state); s {
	case Idle, Working, Blocked, Done, Error:
		r.State = s
	case "clear":
		r.Clear = true
		return r, false, true
	default:
		return r, false, false
	}
	if r.State == Blocked && (kind == "permission" || kind == "question" || kind == "auth") {
		r.Kind = kind
	}
	if r.State == Working || r.State == Blocked {
		if n, err := strconv.Atoi(progress); err == nil && n >= 0 && n <= 100 {
			r.Progress = n
		}
	}
	return r, false, true
}

func validID(id string) bool {
	segments := strings.Split(id, "/")
	if len(id) > 128 || len(segments) > 8 {
		return false
	}
	for _, s := range segments {
		if !segmentRE.MatchString(s) {
			return false
		}
	}
	return true
}

func decodeText(enc string) (string, bool) {
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(enc, "="))
	if err != nil || len(raw) > 2048 || !utf8.Valid(raw) {
		return "", false
	}
	for _, c := range string(raw) {
		if c < 0x20 || (c >= 0x7f && c <= 0x9f) {
			return "", false
		}
	}
	return string(raw), true
}

// Records holds the live records of one terminal.
type Records struct {
	root     *Report
	children map[string]Report
}

func (rs *Records) Apply(r Report) {
	if r.ID == "" {
		if r.Clear {
			rs.Reset()
			return
		}
		rs.root = &r
		return
	}
	if r.Clear {
		for id := range rs.children {
			if id == r.ID || strings.HasPrefix(id, r.ID+"/") {
				delete(rs.children, id)
			}
		}
		return
	}
	if rs.children == nil {
		rs.children = map[string]Report{}
	}
	if _, exists := rs.children[r.ID]; !exists && len(rs.children) >= maxRecords {
		return
	}
	rs.children[r.ID] = r
}

// Reset drops everything.
func (rs *Records) Reset() { rs.root, rs.children = nil, nil }

// EndProgram is called when a shell prompt returns: results stay, live states go.
func (rs *Records) EndProgram() {
	rs.children = nil
	if rs.root != nil && rs.root.State != Done && rs.root.State != Error {
		rs.root = nil
	}
}

func (rs *Records) Root() (Report, bool) {
	if rs.root == nil {
		return Report{}, false
	}
	return *rs.root, true
}

// Waiting returns a part of the program that needs a person, such as a trust
// question at startup or a subagent asking for permission.
func (rs *Records) Waiting() (Report, bool) {
	for _, r := range rs.children {
		if r.State == Blocked {
			return r, true
		}
	}
	return Report{}, false
}

// FromTitle reads the state that Gemini CLI and Claude Code put into the window
// title. It counts only when an agent does not report by itself.
func FromTitle(title string) (State, bool) {
	for icon, s := range map[string]State{"◇": Idle, "✦": Working, "✋": Blocked, "⏲": Working,
		"✳": Idle, "◐": Working, "◑": Working} {
		if strings.HasPrefix(title, icon+" ") {
			return s, true
		}
	}
	return "", false
}

// ActiveChildren counts subagents that are still running.
func (rs *Records) ActiveChildren() int {
	n := 0
	for _, r := range rs.children {
		if r.State == Working || r.State == Blocked {
			n++
		}
	}
	return n
}
