package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/store"
)

func TestTitles(t *testing.T) {
	for ask, want := range map[string]string{
		"我已经安装了ai-dashboard和tengen两个仓库\n我希望给看板的统计页增加“额度走势”，显示最近 30 天。":                         "给看板的统计页增加“额度走势”，显示最近 30 天",
		"我已经装好了两个仓库，帮我把按钮改成蓝色，谢谢":                                                              "把按钮改成蓝色",
		"现在的登录页太丑了。请重新设计登录页。":                                                                  "重新设计登录页",
		"1. 修复导出时中文乱码\n2. 加上测试":                                                                "修复导出时中文乱码",
		"@opus @gemini 做一个记账网页！":                                                               "做一个记账网页",
		"I already have two repos. Please add a dark mode to app.js. Do not touch the server.": "add a dark mode to app.js",
		"口令是 abc，写成 password=abc":                                                              "",
		"把 https://x.io/?token=1 改成新的":                                                         "",
		"继续":                                                                                   "",
		"这个仓库是做什么的？":                                                                           "",
		"/review 修复问题":                                                                         "",
		"不要改服务器":                                                                               "",
		"":                                                                                     "",
		strings.Repeat("给看板增加一个很长很长的功能", 9):                                                    shorten(strings.Repeat("给看板增加一个很长很长的功能", 9), maxTitle),
	} {
		if got := goalIn(ask); got != want {
			t.Errorf("%q gives %q, not %q", ask, got, want)
		}
	}
	at := time.Now()
	named, again := store.Workspace{Name: "登录功能", Named: true}, store.Workspace{Name: "登录功能", Named: true, AcceptedAt: &at}
	r := outcome{asked: []string{"继续", "把标题改短"}, title: "增加登录页"}
	for _, x := range []struct {
		r    outcome
		w    store.Workspace
		want string
	}{{r, named, "登录功能"}, {r, again, "增加登录页"}, {outcome{asked: r.asked}, again, "把标题改短"}, {outcome{asked: []string{"继续"}}, again, "登录功能"}} {
		if got := x.r.titled(x.w); got != x.want {
			t.Errorf("%q, not %q", got, x.want)
		}
	}
}

// What the lead calls it is the title of the commit, in the record of the
// project, and when it is taken back. The next result has one of its own.
func TestLeadTitlesCommit(t *testing.T) {
	e := team(t, false, false)
	repo := must(e.hub.repo(e.ws.RepoID))
	if err := e.hub.store.Update(func(d *store.Data) error {
		store.Find(d.Workspaces, func(w *store.Workspace) bool { return w.ID == e.ws.ID }).Named = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	last := func() string {
		out, err := exec.Command("git", "-C", repo.Path, "log", "-1", "--format=%s|%b").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	apply := func(file string) {
		t.Helper()
		os.WriteFile(filepath.Join(e.ws.Path, file), []byte("x"), 0o644)
		if _, err := e.hub.AcceptAll(e.ws.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	e.ok("Kept", "record", ToolArgs{Title: " **Add a trend\nof the quotas.** ", Record: "What there is now."})
	apply("a.txt")
	if got := last(); got != "Add a trend of the quotas|" {
		t.Error(got)
	}
	contains(t, "the record", must(e.hub.Record(repo.ID)).Text, " Add a trend of the quotas\n")
	if err := e.hub.UndoAll(e.ws.ID); err != nil {
		t.Fatal(err)
	}
	if got := last(); got != "Undo: Add a trend of the quotas|" {
		t.Error(got)
	}
	apply("b.txt") // with what was taken back
	if got := last(); got != "Add a trend of the quotas|" {
		t.Error(got)
	}
	apply("c.txt")
	if got := last(); strings.Contains(got, "trend") {
		t.Error(got)
	}
}
