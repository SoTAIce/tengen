package gitx

import (
	"strconv"
	"strings"
)

const (
	maxLinesPerFile = 3000
	maxLineLength   = 2000
)

type DiffResult struct {
	Base    string  `json:"base"`
	Commits int     `json:"commits"`
	Dirty   bool    `json:"dirty"`
	Files   []*File `json:"files"`
}

type File struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"`
	Status    string `json:"status"` // added, deleted, renamed, modified
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Hunks     []Hunk `json:"hunks"`
}

type Hunk struct {
	Header string `json:"header"`
	Lines  []Line `json:"lines"`
}

type Line struct {
	Op   string `json:"op"` // "+", "-" or " "
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Text string `json:"text"`
}

// ParseDiff reads git's unified diff format. Hunk line counts decide where a
// hunk ends, so file content that looks like a header cannot confuse it.
func ParseDiff(in string) *DiffResult {
	res := &DiffResult{Files: []*File{}}
	var f *File
	var oldNo, newNo, oldLeft, newLeft, kept int
	for _, raw := range strings.Split(in, "\n") {
		if f != nil && (oldLeft > 0 || newLeft > 0) {
			if strings.HasPrefix(raw, `\`) {
				continue
			}
			l := Line{Op: " "}
			if raw != "" {
				l.Op, l.Text = raw[:1], strings.TrimSuffix(raw[1:], "\r")
			}
			switch l.Op {
			case "+":
				l.New = newNo
				newNo, newLeft, f.Added = newNo+1, newLeft-1, f.Added+1
			case "-":
				l.Old = oldNo
				oldNo, oldLeft, f.Removed = oldNo+1, oldLeft-1, f.Removed+1
			default:
				l.Old, l.New = oldNo, newNo
				oldNo, newNo, oldLeft, newLeft = oldNo+1, newNo+1, oldLeft-1, newLeft-1
			}
			if kept >= maxLinesPerFile {
				f.Truncated = true
				continue
			}
			kept++
			if len(l.Text) > maxLineLength {
				l.Text = strings.ToValidUTF8(l.Text[:maxLineLength], "") + "…"
			}
			h := &f.Hunks[len(f.Hunks)-1]
			h.Lines = append(h.Lines, l)
			continue
		}
		switch {
		case strings.HasPrefix(raw, "diff --git "):
			f = &File{Status: "modified", Hunks: []Hunk{}, Path: headerPath(raw)}
			kept = 0
			res.Files = append(res.Files, f)
		case f == nil:
		case strings.HasPrefix(raw, "new file mode"):
			f.Status = "added"
		case strings.HasPrefix(raw, "deleted file mode"):
			f.Status = "deleted"
		case strings.HasPrefix(raw, "rename from "):
			f.Status, f.OldPath = "renamed", unquote(raw[len("rename from "):])
		case strings.HasPrefix(raw, "rename to "):
			f.Path = unquote(raw[len("rename to "):])
		case strings.HasPrefix(raw, "Binary files "):
			f.Binary = true
		case strings.HasPrefix(raw, "--- ") || strings.HasPrefix(raw, "+++ "):
			if p := unquote(raw[4:]); p != "/dev/null" && len(p) > 2 {
				f.Path = p[2:]
			}
		case strings.HasPrefix(raw, "@@ "):
			var ok bool
			if oldNo, oldLeft, newNo, newLeft, ok = parseHunk(raw); ok {
				f.Hunks = append(f.Hunks, Hunk{Header: raw, Lines: []Line{}})
			}
		}
	}
	return res
}

func parseHunk(h string) (oldNo, oldN, newNo, newN int, ok bool) {
	fields := strings.Fields(h)
	if len(fields) < 4 {
		return
	}
	parse := func(s string) (int, int, bool) {
		start, count, has := strings.Cut(s[1:], ",")
		a, err := strconv.Atoi(start)
		b := 1
		if has {
			var err2 error
			if b, err2 = strconv.Atoi(count); err2 != nil {
				return 0, 0, false
			}
		}
		return a, b, err == nil
	}
	var ok1, ok2 bool
	oldNo, oldN, ok1 = parse(fields[1])
	newNo, newN, ok2 = parse(fields[2])
	return oldNo, oldN, newNo, newN, ok1 && ok2
}

// headerPath reads the path from "diff --git a/x b/x". It is only the last word
// for files without ---/+++ lines (empty, binary, mode change), whose two paths
// are equal.
func headerPath(line string) string {
	rest := strings.TrimPrefix(line, "diff --git ")
	if strings.HasPrefix(rest, `"`) {
		if i := strings.Index(rest, `" "`); i > 0 {
			if p := unquote(rest[:i+1]); len(p) > 2 {
				return p[2:]
			}
		}
		return rest
	}
	if half := len(rest) / 2; half > 2 {
		return rest[2:half]
	}
	return rest
}

func unquote(p string) string {
	p = strings.TrimSuffix(p, "\t")
	if strings.HasPrefix(p, `"`) {
		if u, err := strconv.Unquote(p); err == nil {
			return u
		}
	}
	return p
}
