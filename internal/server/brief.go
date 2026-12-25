package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/look"
	"tengen/internal/status"
	"tengen/internal/store"
)

// What a team knows in common. A helper sees nothing of the conversation of its
// lead, and whatever the lead forgets to pass on is lost. So each helper gets
// the user's own words, the brief of the lead, who does what, and what the
// others have handed over; and can read the newest state of it at any time.

// How much of each there may be, in characters. All of it goes into a command
// line, which has a limit on Windows. The tool brief gives what does not fit, in
// parts, because agents shorten long answers of tools as well.
const (
	maxWords    = 5000
	maxBrief    = 5000
	maxHandover = 1200  // of one helper
	maxNeeded   = 4000  // of one on whose work it builds
	maxDone     = 8000  // of all of them
	maxPrompt   = 20000 // of a task with all that
	maxPart     = 8000
)

// setBrief keeps what a lead tells its whole team.
func (h *Hub) setBrief(lead store.Terminal, text, doneWhen string) (string, error) {
	doneWhen = asList(doneWhen)
	if doneWhen == "" && lead.DoneWhen != "" {
		if h.outdated(lead) {
			return "", errors.New("the user has asked for something new since these conditions were set, so say again with done_when what has to be true at the end. They were:\n" + lead.DoneWhen)
		}
		doneWhen = lead.DoneWhen
	}
	if doneWhen == "" {
		return "", errors.New("say with done_when what has to be true at the end, so that it can be checked")
	}
	if n := len([]rune(text + doneWhen)); n > maxBrief {
		return "", fmt.Errorf("the brief has %d characters, keep it below %d: only what everybody needs", n, maxBrief)
	}
	at := time.Now()
	if err := h.editTerminal(lead.ID, func(t *store.Terminal) { t.Brief, t.DoneWhen, t.BriefAt = text, doneWhen, &at }); err != nil {
		return "", err
	}
	h.changed()
	var busy []string
	for _, t := range h.helpers(lead.ID) {
		if h.isActive(t.ID) {
			busy = append(busy, label(t))
		}
	}
	if len(busy) > 0 {
		return "The brief is kept. These helpers are at work with the earlier one, and read this one before they finish: " + strings.Join(busy, "; "), nil
	}
	return "The brief is kept. Every helper you start gets it, with the user's own words.", nil
}

// outdated is true for a brief from before the latest request of the user.
func (h *Hub) outdated(lead store.Terminal) bool {
	return lead.BriefAt != nil && lead.BriefAt.Before(h.askedAt(lead.ID))
}

var listed = regexp.MustCompile(`^\s*([-*+]|\d+[.)、])\s*`)

// asList writes one condition per line as a list.
func asList(text string) string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(listed.ReplaceAllString(l, "")); l != "" {
			out = append(out, "- "+l)
		}
	}
	return strings.Join(out, "\n")
}

// readBrief gives the newest state, or all that one helper has handed over.
func (h *Hub) readBrief(t store.Terminal, id, part string) (string, error) {
	if id == "" {
		return paged(h.teamContext(t, true), part)
	}
	for _, x := range h.crewOf(h.top(t).ID) {
		if x.ID != id {
			continue
		}
		if a := h.handedOver(x); a != "" {
			return paged(a, part)
		}
		return "", errors.New("that helper has not handed over anything yet")
	}
	return "", fmt.Errorf("there is no helper %q", id)
}

// handedOver is the whole last answer of a helper, if it is not at work again.
func (h *Hub) handedOver(t store.Terminal) string {
	if h.isActive(t.ID) {
		return ""
	}
	turns, err := h.Result(t.ID)
	if err != nil || len(turns) == 0 {
		return ""
	}
	last := turns[len(turns)-1]
	if last.Failed != "" || last.Unfinished {
		return ""
	}
	return strings.TrimSpace(last.Answer)
}

// paged cuts a long text into parts, at the end of a line if there is one.
func paged(text, part string) (string, error) {
	var parts []string
	for r := []rune(text); len(r) > 0; {
		n := min(len(r), maxPart)
		if n < len(r) {
			for i := n; i > n/2; i-- {
				if r[i-1] == '\n' {
					n = i
					break
				}
			}
		}
		parts, r = append(parts, string(r[:n])), r[n:]
	}
	at := 1
	if part != "" {
		var err error
		if at, err = strconv.Atoi(part); err != nil || at < 1 || at > len(parts) {
			return "", fmt.Errorf("there is no part %q, only 1 to %d", part, len(parts))
		}
	}
	if len(parts) < 2 {
		return text, nil
	}
	out := parts[at-1] + fmt.Sprintf("\n\n[Part %d of %d", at, len(parts))
	if at < len(parts) {
		out += fmt.Sprintf(". Go on reading with part %d", at+1)
	}
	return out + "]", nil
}

// buildsOn checks the helpers after which another one shall start. A part that
// others need has to be finished and merged, or they would work without it.
func (h *Hub) buildsOn(lead store.Terminal, after string) (ids []string, err error) {
	for _, id := range strings.FieldsFunc(after, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		t, err := h.helper(lead.ID, id)
		if err != nil {
			return nil, err
		}
		if h.isActive(id) {
			return nil, fmt.Errorf("%s is still working. Wait for it, merge it, and start this part then", label(t))
		}
		if files := h.unmerged(t); len(files) > 0 {
			return nil, fmt.Errorf("merge %s first, or this part would work without %s", label(t), strings.Join(files, ", "))
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// unmerged lists what a helper has made that its lead does not have, also when
// the lead has taken an earlier state of it.
func (h *Hub) unmerged(t store.Terminal) (files []string) {
	w, _, err := h.workspace(t.WorkspaceID)
	if err != nil || w.Parent == "" {
		return nil
	}
	from, err := gitx.Pending(w.Path, w.Base, w.Merged)
	if err != nil {
		return nil
	}
	d, err := gitx.DiffFrom(w.Path, from)
	if err != nil {
		return nil
	}
	for _, f := range d.Files {
		files = append(files, f.Path)
	}
	return files
}

// looksLike is a mark of all that people will look at in the copy of t and that is
// not the same in the original. It is empty if there is nothing of that kind.
func (h *Hub) looksLike(t store.Terminal) string {
	sum, found := sha256.New(), false
	for _, w := range h.places(t.WorkspaceID) {
		if w.Main {
			return ""
		}
		d, err := gitx.Diff(w.Path, w.Base)
		if err != nil {
			return ""
		}
		for _, f := range d.Files {
			if !seenByPeople.MatchString(f.Path) {
				continue
			}
			if raw, err := os.ReadFile(filepath.Join(w.Path, filepath.FromSlash(f.Path))); err == nil {
				found = true
				fmt.Fprintf(sum, "%q %x\n", f.Path, sha256.Sum256(raw))
			}
		}
	}
	if !found {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// saw notes that the lead t has seen its pages in this state, or was told to.
func (h *Hub) saw(id, state string) {
	h.editTerminal(id, func(t *store.Terminal) { t.Seen = state })
}

// notYet begins what a lead is told that wants to stop too early.
const notYet = "[Tengen] Not finished yet:"

// restAfter is how long a lead has to rest before that is looked into.
var restAfter = 1500 * time.Millisecond

// checkEnd looks, when a lead has stopped, whether its work can be over. That a
// model stops only means that it wants to. If something is plainly missing it is
// sent back, once for each request of the user; else the user is told.
func (h *Hub) checkEnd(id string) {
	time.Sleep(restAfter)
	x, ok := h.view(id)
	if ok && x.Running && x.Status.State == status.Error { // it said that it is done
		h.mu.Lock()
		h.unread[id] = true
		h.mu.Unlock()
		h.changed()
		return
	}
	if !ok || !x.Running || x.Status.State != status.Done && x.Status.State != status.Idle || x.Halted || h.compacts(id) {
		return
	}
	for _, t := range h.helpers(id) {
		if h.isActive(t.ID) { // it will be woken
			return
		}
	}
	h.crew.mu.Lock()
	news := len(h.crew.news[id]) > 0
	h.crew.mu.Unlock()
	if news {
		return
	}
	asked := h.askedAt(id)
	if h.checked(x.Terminal) {
		fails, where := h.checkFails(x.Terminal, asked)
		if now, ok := h.view(id); !ok || !now.Running || now.Halted || now.Compacting || now.Status.State != status.Done && now.Status.State != status.Idle {
			return // the user has said something in the meantime
		}
		if fails != "" {
			h.note(id, "", "check", strings.TrimSpace(h.checkOf(where)))
			if h.Send(id, notYet+" "+fails) == nil {
				return
			}
		}
	}
	if missing := h.missing(x.Terminal); isLead(x.Terminal) && len(missing) > 0 {
		h.note(id, "", "gate", strings.Join(missing, " "))
		if h.Send(id, notYet+" "+strings.Join(missing, " ")+" Then end with the full report for the user again. If there is a reason to leave it as it is, say so in the report.") == nil {
			return
		}
	}
	if isLead(x.Terminal) {
		h.saw(id, h.looksLike(x.Terminal))
	}
	h.mu.Lock()
	h.unread[id] = true
	h.mu.Unlock()
	h.changed()
}

// askedAt is when the user has made the latest request.
func (h *Hub) askedAt(id string) time.Time {
	turns, err := h.Result(id)
	if err != nil {
		return time.Time{}
	}
	for _, t := range slices.Backward(turns) {
		if !strings.HasPrefix(t.Ask, "[Tengen]") { // or we have told it something
			return t.Start
		}
	}
	return time.Time{}
}

func (h *Hub) checkOf(workspaceID string) string {
	_, repo, _ := h.workspace(workspaceID)
	return repo.Check
}

func (h *Hub) missing(lead store.Terminal) (out []string) {
	turns, err := h.Result(lead.ID)
	if err != nil || len(turns) == 0 || turns[len(turns)-1].Answer == "" || turns[len(turns)-1].Failed != "" {
		return nil
	}
	return h.missingSince(lead, turns[len(turns)-1].Start)
}

func (h *Hub) missingSince(lead store.Terminal, asked time.Time) (out []string) {
	busy := map[string]bool{} // since then
	for _, e := range lead.Log {
		if e.At.Before(asked) {
			continue
		}
		if e.Kind == "gate" {
			return nil // it has been told
		}
		busy[e.Helper] = true
	}
	if files := h.unresolved(lead); len(files) > 0 {
		out = append(out, fmt.Sprintf("There are still conflict markers in %s, from a merge that is not finished. Decide on what stays, and take the markers out.", strings.Join(files, ", ")))
	}
	for _, t := range h.helpers(lead.ID) {
		if t.CreatedAt.Before(asked) && !busy[t.ID] {
			continue // of an earlier request, about which the lead has decided
		}
		if files := h.unmerged(t); len(files) > 0 {
			out = append(out, fmt.Sprintf("You do not have all that %s made (%s). Merge it, or say in the report why not.", label(t), strings.Join(files, ", ")))
		}
	}
	if now := h.looksLike(lead); now != "" && now != lead.Seen {
		out = append(out, "Nobody has seen the result as people will see it since it was last changed. Open it with look, and have put right what is not good.")
	}
	if len(out) > 0 && h.recorded(lead) && (lead.RecordAt == nil || lead.RecordAt.Before(asked)) {
		out = append(out, "The record of the project has no entry about this yet either. Write it with record.") // not worth a turn of its own
	}
	return out
}

// unresolved lists the files of a lead in which a merge has left conflicts.
func (h *Hub) unresolved(lead store.Terminal) (out []string) {
	w, _, err := h.workspace(lead.WorkspaceID)
	if err != nil {
		return nil
	}
	for _, p := range h.places(w.ID) {
		files, _ := gitx.Unresolved(p.Path)
		out = append(out, files...)
	}
	return
}

// teamContext is what t is told about the task as a whole: a helper when it
// starts, a lead when it takes over. With whole nothing is left out.
func (h *Hub) teamContext(t store.Terminal, whole bool) string {
	top := h.top(t)
	leads := top.ID == t.ID
	words := h.userWords(top)
	zh := strings.IndexFunc(strings.Join(words, ""), func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
	pick := func(en, chinese string) string {
		if zh {
			return chinese
		}
		return en
	}
	short := false
	limit := func(text string, n int) string {
		if whole || len([]rune(text)) <= n {
			return text
		}
		short = true
		return cutAt(text, n)
	}
	fitting := func(parts []string, n int) string {
		if whole {
			return strings.Join(parts, "\n\n")
		}
		kept := strings.Join(fit(parts, n), "\n\n")
		short = short || kept != strings.Join(parts, "\n\n")
		return kept
	}
	var b strings.Builder
	if leads {
		b.WriteString(pick("# Where this task stands", "# 这个任务目前的情况"))
	} else {
		b.WriteString(pick("# What the whole team knows\n\nThis is the background. Your part is the task you were given.", "# 整个团队都知道的信息\n\n这些是背景，你要做的是交给你的那一部分。"))
	}
	section := func(title, text string) {
		if text != "" {
			b.WriteString("\n\n## " + title + "\n\n" + text)
		}
	}
	if !leads || whole { // else it gets the conversation itself
		section(pick("The user's own words, oldest first", "用户的原话（从早到晚）"), fitting(words, maxWords))
	}
	if top.PlanState == "approved" && (leads || whole) {
		section(pick("The plan that the user approved", "用户同意的分工"), limit(top.Plan, maxNeeded))
	}
	var briefs []string
	for p, up := t, false; ; up = true {
		if p.Brief != "" && (up || isLead(p)) {
			briefs = append([]string{p.Brief + "\n\n**" + pick("Done when", "怎样算完成") + "**\n\n" + p.DoneWhen}, briefs...)
		}
		var err error
		if p.Parent == "" {
			break
		} else if p, err = h.terminal(p.Parent); err != nil {
			break
		}
	}
	section(pick("Brief of the lead", "负责人的简报"), strings.Join(briefs, "\n\n"))

	var who, needed, done []string
	crew := h.crewOf(top.ID)
	if !leads && !slices.ContainsFunc(crew, func(x store.Terminal) bool { return x.ID == t.ID }) {
		crew = append(crew, t) // it is only about to start
	}
	for _, x := range crew {
		state, answer := pick("at work", "正在做"), ""
		if x.ID != t.ID {
			answer = h.handedOver(x)
		}
		switch {
		case x.ID == t.ID:
			state = pick("this is you", "就是你")
		case h.isActive(x.ID):
		case answer != "":
			state = pick("has finished", "已完成")
		default:
			state = pick("has stopped without an answer", "已停止，没有交接")
		}
		in := ""
		if h.repoNames(top.WorkspaceID) != nil {
			if _, repo, err := h.workspace(x.WorkspaceID); err == nil {
				in = pick(", in ", "，在 ") + h.called(repo)
			}
		}
		who = append(who, fmt.Sprintf("- %s, %s (%s%s): %s", x.ID, x.Name, strings.TrimSpace(x.Agent+" "+x.Model), in, state))
		if answer == "" {
			continue
		}
		files := ""
		w, _, err := h.workspace(x.WorkspaceID)
		switch left := strings.Join(h.unmerged(x), ", "); {
		case err != nil:
		case left != "" && w.Merged != "":
			files = pick("The lead has taken an earlier state of its files over, but not yet the latest changes to: ", "负责人已合并它较早的版本，但还没合并最新改动：") + left
		case left != "":
			files = pick("The lead has not taken over its files yet: ", "负责人还没合并它的文件：") + left
		case w.Merged != "":
			files = pick("The lead has taken its files over.", "它的文件已经由负责人合并。")
		}
		if files != "" {
			files += "\n\n"
		}
		if slices.Contains(t.After, x.ID) {
			needed = append(needed, "### "+x.Name+"\n\n"+files+limit(answer, maxNeeded))
		} else {
			done = append(done, "### "+x.Name+"\n\n"+files+limit(answer, maxHandover))
		}
	}
	section(pick("What you build on", "你要接着做的部分"), strings.Join(needed, "\n\n"))
	section(pick("Who does what", "谁在做什么"), strings.Join(who, "\n"))
	section(pick("What others have handed over", "其他人的交接"), fitting(done, max(maxDone-len([]rune(strings.Join(needed, ""))), 2000)))
	if short {
		b.WriteString("\n\n" + pick("Something was left out (…). Read all of it with brief, and all that one helper has handed over with brief and its id.", "有内容因为太长被省略（…）。用 brief 可以读到全部，加上某个帮手的 ID 可以读它的完整交接。"))
	}
	return b.String()
}

// stands is what a new lead has to know that is not in the conversation. It is
// empty at the beginning of a task.
func (h *Hub) stands(t store.Terminal) string {
	if t.Brief == "" && t.PlanState != "approved" && len(h.helpers(t.ID)) == 0 {
		return ""
	}
	return h.teamContext(t, false)
}

// changedBrief is what a helper that goes on has to be told about the brief, if
// that is newer than its latest task before some time.
func (h *Hub) changedBrief(lead, t store.Terminal, before time.Time) string {
	told := t.CreatedAt
	for _, e := range lead.Log {
		if e.Helper == t.ID && e.At.Before(before) && (e.Kind == "more" || e.Kind == "you-more" || e.Kind == "redo" || e.Kind == "resume") {
			told = e.At
		}
	}
	if lead.BriefAt == nil || !lead.BriefAt.After(told) {
		return ""
	}
	return agent.NewBrief(lead.Brief, lead.DoneWhen)
}

// userWords is all that the user has said about a task: to the lead, to helpers,
// and as answers to questions.
func (h *Hub) userWords(top store.Terminal) (out []string) {
	type said struct {
		at   time.Time
		text string
	}
	var all []said
	add := func(at time.Time, text string) {
		if text = strings.TrimSpace(text); text != "" && !strings.HasPrefix(text, "[Tengen]") {
			all = append(all, said{at, text})
		}
	}
	turns, _ := h.Chat(top.WorkspaceID)
	for _, y := range turns {
		add(y.Start, agent.WithoutNote(y.Ask))
		for _, s := range y.Steps {
			if s.Kind == "you" {
				add(s.At, s.Text)
			}
		}
	}
	if len(all) == 0 {
		add(top.CreatedAt, agent.WithoutNote(top.Prompt))
	}
	if top.PlanAt != nil && top.PlanState == "approved" {
		add(*top.PlanAt, top.PlanNote)
	}
	names := map[string]string{}
	for _, x := range h.crewOf(top.ID) {
		names[x.ID] = x.Name
	}
	for _, t := range append([]store.Terminal{top}, h.crewOf(top.ID)...) {
		for _, e := range t.Log {
			switch e.Kind {
			case "answer":
				add(e.At, e.Text)
			case "you", "you-reply", "you-more", "redo":
				if e.Text == "" {
					break
				}
				add(e.At, "@"+names[e.Helper]+": "+e.Text)
			}
		}
	}
	slices.SortStableFunc(all, func(a, b said) int { return a.at.Compare(b.at) })
	for _, s := range all {
		if !slices.Contains(out, s.text) {
			out = append(out, s.text)
		}
	}
	return out
}

// fit leaves out parts from the middle until the rest is short enough: the
// first says what it is all about, and the last what counts now.
func fit(parts []string, limit int) []string {
	if len(parts) == 0 {
		return nil
	}
	size := func(s string) int { return len([]rune(s)) }
	first := cutAt(parts[0], limit)
	left, from := limit-size(first), len(parts)
	for from > 1 && size(parts[from-1]) <= left {
		from--
		left -= size(parts[from])
	}
	if from == 1 {
		return append([]string{first}, parts[1:]...)
	}
	if from == len(parts) && len(parts) > 1 { // not even the last one has room
		first = cutAt(parts[0], limit/2)
		return []string{first, "…", cutAt(parts[len(parts)-1], limit-size(first))}
	}
	return append([]string{first, "…"}, parts[from:]...)
}

func cutAt(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}

// Reply is what a tool gives back. The files are pictures.
type Reply struct {
	Text  string   `json:"text"`
	Files []string `json:"files,omitempty"`
}

var (
	seenByPeople = regexp.MustCompile(`(?i)\.(html?|css|scss|less|svg|jsx|tsx|vue|svelte)$`)
	localPage    = regexp.MustCompile(`(?i)^https?://(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(/|$)`)
)

// lookAt shows an agent a page that it or its helpers have made.
func (h *Hub) lookAt(ctx context.Context, t store.Terminal, page, script string) (Reply, error) {
	w, _, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return Reply{}, err
	}
	address, err := pageAddress(w.Path, page)
	for _, s := range h.sides(w.ID) { // or in one of the other repositories
		if err == nil {
			break
		}
		name := page
		if repo, e := h.repo(s.RepoID); e == nil {
			name = strings.TrimPrefix(strings.TrimPrefix(page, h.called(repo)+"/"), repo.Name+"/")
		}
		if other, e := pageAddress(s.Path, name); e == nil {
			address, err = other, nil
		}
	}
	if err != nil {
		return Reply{}, err
	}
	seen := h.looksLike(t)
	r, err := look.At(ctx, address, script, h.looksOf(t.ID))
	if errors.Is(err, look.ErrNoBrowser) {
		h.note(t.ID, "", "look", page) // it has tried
		h.saw(t.ID, seen)
		return Reply{}, fmt.Errorf("%w. Say in your report that nobody has looked at it", err)
	}
	if err != nil {
		return Reply{}, err
	}
	out := Reply{Text: fmt.Sprintf("%s, titled %q, as people see it.", page, r.Title)}
	for i, s := range r.Shots {
		out.Files = append(out.Files, s.Path)
		out.Text += fmt.Sprintf("\n- %s, %d wide: the page is %d high, the window %d.", s.Name, s.Width, s.Page, s.Height)
		if s.Wide > 0 {
			out.Text += fmt.Sprintf(" It goes %d beyond the right edge.", s.Wide)
		}
		if i < len(r.Said) && r.Said[i] != "" {
			out.Text += " Your script returned: " + r.Said[i]
		}
	}
	if len(r.Problems) > 0 {
		out.Text += "\nProblems:\n- " + strings.Join(r.Problems, "\n- ")
	}
	out.Text += "\nJudge it as the person it is for: is what matters most seen first? Is it crowded, cut off, out of line or plain ugly? Does text stand there that is only for developers? Name the worst things, have them put right, and look again."
	h.note(t.ID, "", "look", page)
	h.saw(t.ID, seen)
	return out, nil
}

func (h *Hub) looksOf(id string) string { return filepath.Join(h.home, "looks", id) }

// pageAddress accepts a file in folder, or a page that is served on this computer.
func pageAddress(folder, page string) (string, error) {
	if page == "" {
		return "", errors.New("say which page: a file in your folder, or an address like http://localhost:3000")
	}
	if localPage.MatchString(page) {
		return page, nil
	}
	if strings.Contains(page, "://") {
		return "", errors.New("only pages on this computer can be shown: a file in your folder, or http://localhost")
	}
	path := page
	if !filepath.IsAbs(path) {
		path = filepath.Join(folder, path)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("there is no page %s in your folder", page)
	}
	if base, err := filepath.EvalSymlinks(folder); err != nil || !inside(base, path) {
		return "", errors.New("that page is not in your folder")
	}
	if i, err := os.Stat(path); err != nil || i.IsDir() {
		return "", fmt.Errorf("%s is no page", page)
	}
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") { // C:/...
		slashed = "/" + slashed
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String(), nil
}

func inside(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
