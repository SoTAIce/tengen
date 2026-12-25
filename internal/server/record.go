package server

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/store"
)

// The record of a project says what was done in it, so that a new conversation
// does not begin from nothing. The lead of a team writes the entry about its task.
// Where there is none, Tengen picks it from the conversation. It is added when
// the result is applied, and the user can change all of it. It is kept outside of the project: there it would end
// up in the result, and copies that change it at the same time would conflict.

const (
	maxRecall   = 4000 // of the record, for a new conversation
	maxPreface  = 1000 // of what the user has written above the entries
	maxEntries  = 5    // for a new conversation
	maxRecorded = 1 << 20
)

type Record struct {
	Text string `json:"text"`
	Off  bool   `json:"off"`
	// Was is the text that the user has edited, if it is saved.
	Was string `json:"was,omitempty"`
}

func (h *Hub) recordDir(repo string) string { return filepath.Join(h.home, "projects", repo) }

func (h *Hub) readRecord(repo string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(h.recordDir(repo), "record.md"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), err
}

func (h *Hub) writeRecord(repo, text string) error {
	if len(text) > maxRecorded {
		return errors.New("the record is too long, take something out")
	}
	if err := os.MkdirAll(h.recordDir(repo), 0o700); err != nil {
		return err
	}
	return store.WriteFile(filepath.Join(h.recordDir(repo), "record.md"), []byte(strings.TrimSpace(text)+"\n"))
}

func (h *Hub) Record(id string) (Record, error) {
	repo, err := h.repo(id)
	if err != nil {
		return Record{}, err
	}
	h.recordMu.Lock()
	defer h.recordMu.Unlock()
	text, err := h.readRecord(id)
	return Record{Text: text, Off: repo.NoRecord}, err
}

// EditRecord takes what the user has made of the record.
func (h *Hub) EditRecord(id string, r Record) error {
	if _, err := h.repo(id); err != nil {
		return err
	}
	h.recordMu.Lock()
	defer h.recordMu.Unlock()
	now, err := h.readRecord(id)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(strings.ReplaceAll(r.Text, "\r\n", "\n"))
	if text != now {
		if now != strings.TrimSpace(strings.ReplaceAll(r.Was, "\r\n", "\n")) {
			return errors.New("the record has got a new entry in the meantime, open it again")
		}
		if err := h.writeRecord(id, text); err != nil {
			return err
		}
	}
	defer h.changed()
	return h.store.Update(func(d *store.Data) error {
		if x := store.Find(d.Repos, func(x *store.Repo) bool { return x.ID == id }); x != nil {
			x.NoRecord = r.Off
		}
		return nil
	})
}

// maxNote is how long the entry of a lead may be, with some patience.
const maxNote = 1500

// recorded tells whether t writes about its work in the record of its project.
// That is up to the lead, which knows what was decided and why.
func (h *Hub) recorded(t store.Terminal) bool {
	if !isLead(t) || t.Parent != "" {
		return false
	}
	w, repo, err := h.workspace(t.WorkspaceID)
	return err == nil && !w.Main && !repo.Scratch && !repo.NoRecord
}

func (h *Hub) setRecord(t store.Terminal, title, text string) (string, error) {
	if text == "" {
		return "", errors.New("the entry is empty")
	}
	if n := len([]rune(text)); n > maxNote {
		return "", fmt.Errorf("the entry has %d characters, keep it below 1200: only what later work needs", n)
	}
	at := time.Now()
	title = oneLine(title)
	if err := h.editTerminal(t.ID, func(x *store.Terminal) { x.Record, x.RecordTitle, x.RecordAt = text, title, &at }); err != nil {
		return "", err
	}
	h.note(t.ID, "", "record", strings.TrimSpace(title+"\n"+text)) // the page shows the first line
	return "Kept. It goes into the record of the project when the user applies the result.", nil
}

var entryHead = regexp.MustCompile(`(?m)^## \d{4}-\d\d-\d\d `)

// recall picks from a record what a new conversation is told: what the user has
// written above the entries, and the latest ones.
func recall(record string) (text string, entries int) {
	at := entryHead.FindAllStringIndex(record, -1)
	first := len(record)
	if len(at) > 0 {
		first = at[0][0]
	}
	var out []string
	left := maxRecall
	if s := strings.TrimSpace(record[:first]); s != "" {
		out = append(out, cutAt(s, maxPreface))
		left -= len([]rune(out[0]))
	}
	var kept []string
	end := len(record)
	for _, m := range slices.Backward(at) {
		s := strings.TrimSpace(record[m[0]:end])
		end = m[0]
		n := len([]rune(s))
		if len(kept) == maxEntries || n > left && len(kept) > 0 {
			break
		}
		kept = append(kept, cutAt(s, left))
		left -= n
	}
	slices.Reverse(kept)
	return strings.Join(append(out, kept...), "\n\n"), len(kept)
}

// past is what a new conversation in a project is told about earlier ones.
func (h *Hub) past(t store.Terminal, w store.Workspace, repo store.Repo) (string, int) {
	if repo.Scratch && len(h.sides(w.ID)) == 0 || w.Main || t.Parent != "" || t.Prompt == "" {
		return "", 0
	}
	for _, x := range h.talkers(w.ID) {
		if x.ID != t.ID {
			return "", 0 // it takes over a conversation
		}
	}
	all := h.places(w.ID)
	out, count := []string{}, 0
	for _, p := range all {
		r, err := h.repo(p.RepoID)
		if err != nil || r.Scratch || r.NoRecord {
			continue
		}
		text, n := h.pastOf(r, isHan(t.Prompt))
		if text == "" {
			continue
		}
		if len(all) > 1 {
			text = "**" + h.called(r) + "**\n\n" + text
		}
		out, count = append(out, text), count+n
	}
	return strings.Join(out, "\n\n"), count
}

func (h *Hub) pastOf(repo store.Repo, han bool) (string, int) {
	h.recordMu.Lock()
	defer h.recordMu.Unlock()
	record, err := h.readRecord(repo.ID)
	if err != nil || record == "" {
		return "", 0
	}
	text, n := recall(record)
	if n > 0 {
		if han {
			text += "\n\n完整报告放在 " + h.recordDir(repo.ID) + "，需要时才去读。"
		} else {
			text += "\n\nThe full reports are in " + h.recordDir(repo.ID) + ". Read them only if you need to."
		}
	}
	return text, n
}

func isHan(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

// outcome is what is known about a result before it is applied.
type outcome struct {
	files []string
	asked []string
	brief string
	until string // when it is done
	said  string // the report
	note  string // what the lead has written for the record
	title string // and in a line
	check *store.Check
}

// outcome collects what the record will say about a workspace, since its files
// were applied the last time.
func (h *Hub) outcome(w store.Workspace) (out outcome) {
	d, err := gitx.Diff(w.Path, w.Base)
	if err != nil {
		return
	}
	for _, f := range d.Files {
		out.files = append(out.files, f.Path)
	}
	var since time.Time
	if w.AcceptedAt != nil {
		since = *w.AcceptedAt
	}
	turns, _ := h.Chat(cmp.Or(w.With, w.ID))
	for _, t := range turns {
		if t.Start.Before(since) {
			continue
		}
		if ask := strings.TrimSpace(agent.WithoutNote(t.Ask)); ask != "" && !strings.HasPrefix(ask, "[Tengen]") {
			out.asked = append(out.asked, ask)
		}
		if t.Answer != "" {
			out.said = t.Answer
		}
	}
	t, err := h.talker(cmp.Or(w.With, w.ID))
	if err != nil {
		return
	}
	if t.RecordAt != nil && t.RecordAt.After(since) {
		out.note, out.title = t.Record, t.RecordTitle
	}
	if t.BriefAt != nil && t.BriefAt.After(since) {
		out.brief, out.until = t.Brief, t.DoneWhen
	}
	return
}

// keepRecord adds an entry for a result that was applied.
func (h *Hub) keepRecord(w store.Workspace, repo store.Repo, r outcome, title string, at time.Time) (entry string, err error) {
	if now, err := h.repo(repo.ID); err != nil || now.NoRecord || len(r.files) == 0 {
		return "", err
	}
	zh := isHan(w.Name + strings.Join(r.asked, ""))
	pick := func(en, chinese string) string {
		if zh {
			return chinese
		}
		return en
	}
	h.recordMu.Lock()
	defer h.recordMu.Unlock()
	record, err := h.readRecord(repo.ID)
	if err != nil {
		return "", err
	}
	defer func() { entry = strings.TrimSpace(entry) }()
	var b strings.Builder
	fmt.Fprintf(&b, "## %s %s\n", at.Format("2006-01-02"), strings.Join(strings.Fields(title), " "))
	line := func(name, text string) {
		if text != "" {
			b.WriteString("\n- " + name + pick(": ", "：") + text)
		}
	}
	asked := r.asked
	if r.note != "" { // says it better than what can be picked from the conversation
		b.WriteString("\n" + strings.TrimSpace(plainHeads(r.note)) + "\n")
		asked = nil
	}
	if len(asked) > 4 {
		asked = append([]string{asked[0], "…"}, asked[len(asked)-3:]...)
	}
	for _, s := range asked {
		line(pick("Asked for", "要求"), shorten(strings.Join(strings.Fields(s), " "), 200))
	}
	files := r.files
	more := ""
	if n := len(files) - 12; n > 0 {
		files, more = files[:12], fmt.Sprintf(pick(" and %d more", " 等，另有 %d 个"), n)
	}
	line(pick("Files", "文件"), strings.Join(files, pick(", ", "、"))+more)
	if !repo.Folder {
		if head, err := gitx.Head(h.gitDir(repo)); err == nil {
			line(pick("Commit", "提交"), head[:min(len(head), 8)])
		}
	}
	if r.said != "" {
		name := fmt.Sprintf("reports/%s-%s.md", at.Format("20060102-150405"), w.ID)
		file := filepath.Join(h.recordDir(repo.ID), filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return "", err
		}
		if err := store.WriteFile(file, []byte("# "+w.Name+"\n\n"+strings.TrimSpace(r.said)+"\n")); err != nil {
			return "", err
		}
		line(pick("Full report", "完整报告"), name)
	}
	if c := r.check; c != nil && c.OK {
		line(pick("Check", "检查"), "`"+c.Command+"` "+pick("passed", "通过"))
	} else if c != nil {
		line(pick("Check", "检查"), "`"+c.Command+"` "+pick("failed, applied anyway", "没有通过，用户仍然采用了"))
	}
	if r.note != "" {
		return b.String(), h.writeRecord(repo.ID, strings.TrimSpace(record+"\n\n"+b.String()))
	}
	part := func(name, text string) {
		if text = strings.TrimSpace(text); text != "" {
			b.WriteString("\n\n**" + name + "**\n\n" + text)
		}
	}
	part(pick("What was decided", "定下的事"), ends(plainHeads(r.brief), 600, 0))
	part(pick("Done when", "怎样算完成"), ends(plainHeads(r.until), 300, 0))
	part(pick("From the report", "报告摘要"), ends(plainHeads(r.said), 700, 300))
	return b.String(), h.writeRecord(repo.ID, strings.TrimSpace(record+"\n\n"+b.String()))
}

// strikeRecord says in the record that a result was taken back.
func (h *Hub) strikeRecord(repo store.Repo, w store.Workspace, a store.Applied, at time.Time) error {
	if now, err := h.repo(repo.ID); err != nil || now.NoRecord || a.Entry == "" {
		return err
	}
	h.recordMu.Lock()
	defer h.recordMu.Unlock()
	record, err := h.readRecord(repo.ID)
	if err != nil {
		return err
	}
	note := "**Taken back on " + at.Format("2006-01-02") + ".** What stands here is not in the project."
	if isHan(w.Name + a.Entry) {
		note = "**" + at.Format("2006-01-02") + " 已撤销。** 这里写的改动现在不在项目里。"
	}
	if head, rest, ok := strings.Cut(a.Entry, "\n"); ok && strings.Contains(record, a.Entry) {
		record = strings.Replace(record, a.Entry, head+"\n\n"+note+"\n"+rest, 1)
	} else { // the user has changed it
		head, _, _ := strings.Cut(a.Entry, "\n")
		record += "\n\n## " + at.Format("2006-01-02") + " " + strings.TrimPrefix(head, "## ") + "\n\n" + note
	}
	return h.writeRecord(repo.ID, strings.TrimSpace(record))
}

var anyHead = regexp.MustCompile(`(?m)^#{1,6}[ \t]+(.+?)[ \t#]*$`)

// plainHeads makes headings bold, so that none is taken for that of an entry.
func plainHeads(s string) string {
	return anyHead.ReplaceAllStringFunc(strings.ReplaceAll(s, "\r\n", "\n"), func(l string) string {
		return "**" + strings.ReplaceAll(anyHead.FindStringSubmatch(l)[1], "**", "") + "**"
	})
}

// ends keeps the beginning of a text, and its end, where a report says what is
// still open.
func ends(s string, first, last int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= first+last {
		return string(r)
	}
	a, z := string(r[:first]), string(r[len(r)-last:])
	if i := strings.LastIndexByte(a, '\n'); i > len(a)/2 {
		a = a[:i]
	}
	if i := strings.IndexByte(z, '\n'); i >= 0 && i < len(z)/2 {
		z = z[i+1:]
	}
	return strings.TrimSpace(a) + "\n…\n" + strings.TrimSpace(z)
}
