package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"narwhal/internal/agent"
	"narwhal/internal/look"
	"narwhal/internal/status"
	"narwhal/internal/store"
)

// What a team knows in common. A helper sees nothing of the conversation of its
// lead, and whatever the lead forgets to pass on is lost. So each helper gets
// the user's own words, the brief of the lead, who does what, and what the
// others have handed over; and can read the newest state of it at any time.

// How much of each there may be, in characters. All of it goes into a command
// line, which has a limit on Windows.
const (
	maxWords    = 5000
	maxBrief    = 5000
	maxHandover = 1200  // of one helper
	maxNeeded   = 4000  // of one on whose work it builds
	maxDone     = 8000  // of all of them
	maxPrompt   = 20000 // of a task with all that
)

// setBrief keeps what a lead tells its whole team.
func (h *Hub) setBrief(lead store.Terminal, text, doneWhen string) (string, error) {
	doneWhen = cmp.Or(asList(doneWhen), lead.DoneWhen)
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

// readBrief gives a helper the newest state, or all that another one has handed over.
func (h *Hub) readBrief(t store.Terminal, id string) (string, error) {
	if id == "" {
		return h.teamContext(t), nil
	}
	for _, x := range h.crewOf(h.top(t).ID) {
		if x.ID != id {
			continue
		}
		if v, _ := h.view(id); v.Answer != "" && !h.isActive(id) {
			turns, err := h.Result(id)
			if err != nil || len(turns) == 0 {
				return v.Answer, err
			}
			return turns[len(turns)-1].Answer, nil
		}
		return "", errors.New("that helper has not handed over anything yet")
	}
	return "", fmt.Errorf("there is no helper %q", id)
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

// unmerged lists what a helper has changed, if its lead has taken none of it.
func (h *Hub) unmerged(t store.Terminal) (files []string) {
	w, repo, err := h.workspace(t.WorkspaceID)
	if err != nil || w.Merged != "" {
		return nil
	}
	d, err := h.diff(w, repo)
	if err != nil {
		return nil
	}
	for _, f := range d.Files {
		files = append(files, f.Path)
	}
	return files
}

// notYet begins what a lead is told that wants to stop too early.
const notYet = "[Narwhal] Not finished yet:"

// restAfter is how long a lead has to rest before that is looked into.
var restAfter = 1500 * time.Millisecond

// checkEnd looks, when a lead has stopped, whether its work can be over. That a
// model stops only means that it wants to. If something is plainly missing it is
// sent back, once for each request of the user; else the user is told.
func (h *Hub) checkEnd(id string) {
	time.Sleep(restAfter)
	x, ok := h.view(id)
	if !ok || !x.Running || x.Status.State != status.Done && x.Status.State != status.Idle || x.Halted {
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
	if missing := h.missing(x.Terminal); len(missing) > 0 {
		h.note(id, "", "gate", strings.Join(missing, " "))
		if h.Send(id, notYet+" "+strings.Join(missing, " ")+" Then end with the full report for the user again. If there is a reason to leave it as it is, say so in the report.") == nil {
			return
		}
	}
	h.mu.Lock()
	h.unread[id] = true
	h.mu.Unlock()
	h.changed()
}

func (h *Hub) missing(lead store.Terminal) (out []string) {
	turns, err := h.Result(lead.ID)
	if err != nil || len(turns) == 0 || turns[len(turns)-1].Answer == "" {
		return nil
	}
	return h.missingSince(lead, turns[len(turns)-1].Start)
}

func (h *Hub) missingSince(lead store.Terminal, asked time.Time) (out []string) {
	var shown, looked time.Time
	for _, e := range lead.Log {
		switch {
		case e.Kind == "gate" && e.At.After(asked):
			return nil // it has been told
		case e.Kind == "merge" && slices.ContainsFunc(strings.Split(e.Text, ", "), seenByPeople.MatchString):
			shown = e.At
		case e.Kind == "look":
			looked = e.At
		}
	}
	for _, t := range h.helpers(lead.ID) {
		if t.CreatedAt.Before(asked) {
			continue // of an earlier request, about which the lead has decided
		}
		if files := h.unmerged(t); len(files) > 0 {
			out = append(out, fmt.Sprintf("You have not taken over what %s made (%s). Merge it, or say in the report why not.", label(t), strings.Join(files, ", ")))
		}
	}
	if shown.After(asked) && looked.Before(shown) {
		out = append(out, "Nobody has seen the result as people will see it. Open it with look, and have put right what is not good.")
	}
	return out
}

// teamContext is what the helper t is told about the task as a whole.
func (h *Hub) teamContext(t store.Terminal) string {
	top := h.top(t)
	words := h.userWords(top)
	zh := strings.IndexFunc(strings.Join(words, ""), func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
	pick := func(en, chinese string) string {
		if zh {
			return chinese
		}
		return en
	}
	var b strings.Builder
	b.WriteString(pick("# What the whole team knows\n\nThis is the background. Your part is the task you were given.", "# 整个团队都知道的信息\n\n这些是背景，你要做的是交给你的那一部分。"))
	section := func(title, text string) {
		if text != "" {
			b.WriteString("\n\n## " + title + "\n\n" + text)
		}
	}
	section(pick("The user's own words, oldest first", "用户的原话（从早到晚）"), strings.Join(fit(words, maxWords), "\n\n"))
	var briefs []string
	for p := t; p.Parent != ""; {
		var err error
		if p, err = h.terminal(p.Parent); err != nil {
			break
		}
		if p.Brief != "" {
			briefs = append([]string{p.Brief + "\n\n**" + pick("Done when", "怎样算完成") + "**\n\n" + p.DoneWhen}, briefs...)
		}
	}
	section(pick("Brief of the lead", "负责人的简报"), strings.Join(briefs, "\n\n"))

	var who, done []string
	crew := h.crewOf(top.ID)
	if !slices.ContainsFunc(crew, func(x store.Terminal) bool { return x.ID == t.ID }) {
		crew = append(crew, t) // it is only about to start
	}
	for _, x := range crew {
		state := pick("at work", "正在做")
		v, _ := h.view(x.ID)
		switch {
		case x.ID == t.ID:
			state = pick("this is you", "就是你")
		case !h.isActive(x.ID) && v.Answer != "":
			state = pick("has finished", "已完成")
		case !h.isActive(x.ID):
			state = pick("has stopped", "已停止")
		}
		who = append(who, fmt.Sprintf("- %s, %s (%s): %s", x.ID, x.Name, strings.TrimSpace(x.Agent+" "+x.Model), state))
		if x.ID == t.ID || h.isActive(x.ID) || v.Answer == "" {
			continue
		}
		limit := maxHandover
		if slices.Contains(t.After, x.ID) {
			limit = maxNeeded
		}
		files := pick("Its files are not in your copy.", "它的文件不在你的副本里。")
		if w, _, err := h.workspace(x.WorkspaceID); err == nil && w.Merged != "" {
			files = pick("The lead has taken its files over.", "它的文件已经由负责人合并。")
		}
		done = append(done, "### "+x.Name+"\n\n"+files+"\n\n"+cutAt(v.Answer, limit))
	}
	section(pick("Who does what", "谁在做什么"), strings.Join(who, "\n"))
	section(pick("What others have handed over", "其他人的交接"), strings.Join(fit(done, maxDone), "\n\n"))
	if strings.Contains(strings.Join(done, ""), "…") {
		b.WriteString("\n\n" + pick("Where something is cut off (…), brief with the id of that helper gives you all of it.", "被截断（…）的部分，用 brief 加上那个帮手的 ID 可以取回全文。"))
	}
	return b.String()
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
		if text = strings.TrimSpace(text); text != "" && !strings.HasPrefix(text, "[Narwhal]") {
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
			case "you", "you-reply", "you-more":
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
	if err != nil {
		return Reply{}, err
	}
	r, err := look.At(ctx, address, script, h.looksOf(t.ID))
	if errors.Is(err, look.ErrNoBrowser) {
		h.note(t.ID, "", "look", page) // it has tried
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
