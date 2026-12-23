package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAccounts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	own := filepath.Join(home, ".claude")
	put := func(path, text string) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(own+"/projects/p/a.jsonl", "talk")
	put(own+"/settings.json", `{"a":1}`)
	put(own+"/.credentials.json", "secret")
	put(own+".json", `{"theme":"dark","oauthAccount":{"emailAddress":"x"},"projects":{"/r":{"hasTrustDialogAccepted":true}}}`)
	narwhal := filepath.Join(home, "nw")
	os.Mkdir(narwhal, 0o700)
	r, err := Load(narwhal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddAccount("antigravity", "x"); err == nil {
		t.Error("antigravity has only one account")
	}
	id, err := r.AddAccount("claude", " Work ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddAccount("claude", "Work"); err == nil {
		t.Error("the same name twice")
	}
	if r.UseAccount("claude", "nope") == nil || r.UseAccount("claude", id) != nil || r.Account("claude") != id || r.Account("codex") != "" {
		t.Error("wrong account in use")
	}
	env := []string{"PATH=/bin", "ANTHROPIC_API_KEY=k", "CLAUDE_CONFIG_DIR=/old"}
	if got, _ := r.WithAccount(env, "claude", ""); !reflect.DeepEqual(got, env) {
		t.Errorf("the user's own account was changed: %q", got)
	}
	got, err := r.WithAccount(env, "claude", id)
	dir := filepath.Join(narwhal, "accounts", "claude", id)
	if want := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=" + dir}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%q %v", got, err)
	}
	read := func(name string) string { raw, _ := os.ReadFile(filepath.Join(dir, name)); return string(raw) }
	if read("projects/p/a.jsonl") != "talk" || read("settings.json") != `{"a":1}` || read(".credentials.json") != "" {
		t.Error("the wrong things are shared")
	}
	if s := read(".claude.json"); !strings.Contains(s, "hasTrustDialogAccepted") || strings.Contains(s, "oauth") {
		t.Error(s)
	}
	// Later changes to the settings arrive, those of the account stay.
	put(own+"/settings.json", `{"a":2}`)
	os.Chtimes(own+"/settings.json", time.Now(), time.Now().Add(time.Minute))
	put(filepath.Join(dir, ".credentials.json"), "other")
	r.WithAccount(env, "claude", id)
	if read("settings.json") != `{"a":2}` || read(".credentials.json") != "other" {
		t.Error("not brought up to date")
	}

	again, _ := Load(narwhal)
	if list := again.Accounts("claude"); len(list) != 2 || list[0].Active || !list[1].Active || list[1].Name != "Work" {
		t.Errorf("%+v", list)
	}
	if again.RemoveAccount("claude", "") == nil {
		t.Error("removed the user's own account")
	}
	if err := again.RemoveAccount("claude", id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err == nil || again.Account("claude") != "" {
		t.Error("still there")
	}
	for _, name := range []string{"/projects/p/a.jsonl", "/.credentials.json"} {
		if _, err := os.Stat(own + name); err != nil {
			t.Error("removing an account deleted something of the user: ", err)
		}
	}
	if _, err := again.WithAccount(env, "claude", id); err == nil {
		t.Error("a removed account can still be used")
	}
}

func TestUsage(t *testing.T) {
	at := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	check := func(name string, got Usage, err error, want Usage) {
		t.Helper()
		for i := range got.Windows {
			got.Windows[i].Resets = got.Windows[i].Resets.UTC()
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	u, err := claudeUsage([]byte(`{"type":"control_response","response":{"request_id":"who","response":{"account":{"email":"a@b.c","subscriptionType":"max","tokenSource":"claude.ai"}}}}
{"type":"control_response","response":{"request_id":"usage","response":{"rate_limits":{"five_hour":{"utilization":12.5,"resets_at":"2026-12-24T01:00:00Z"},"seven_day":{"utilization":null,"resets_at":null},"seven_day_opus":null,"model_scoped":[{"display_name":"Fable","utilization":3,"resets_at":"2026-12-24T01:00:00Z"}]}}}}`))
	check("claude", u, err, Usage{SignedIn: true, Email: "a@b.c", Plan: "max", Windows: []Window{{"", fiveHours, 12.5, at}, {"Fable", oneWeek, 3, at}}})
	u, err = claudeUsage([]byte(`{"response":{"request_id":"who","response":{"account":{"tokenSource":"none"}}}}
{"response":{"request_id":"usage","response":{"rate_limits":null}}}`))
	check("claude signed out", u, err, Usage{})
	if _, err = claudeUsage([]byte(`{"response":{"request_id":"usage","error":"Unsupported control request subtype: get_usage"}}`)); err == nil {
		t.Error("an old version was not noticed")
	}

	u, err = codexUsage([]byte(`{"id":1,"result":{}}
{"method":"x"}
{"id":2,"result":{"account":{"type":"chatgpt","email":"a@b.c","planType":"plus"}}}
{"id":3,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":34,"windowDurationMins":300,"resetsAt":1798074000},"secondary":null},"rateLimitsByLimitId":{"codex":{"limitId":"codex","primary":{"usedPercent":34}},"spark":{"limitId":"spark","limitName":"Spark","primary":{"usedPercent":1,"windowDurationMins":10080}}}}}`))
	check("codex", u, err, Usage{SignedIn: true, Email: "a@b.c", Plan: "plus", Windows: []Window{{"", fiveHours, 34, at}, {"Spark", oneWeek, 1, time.Time{}}}})
	u, err = codexUsage([]byte(`{"id":2,"result":{"account":null}}
{"id":3,"error":{"message":"codex account authentication required to read rate limits"}}`))
	check("codex signed out", u, err, Usage{})

	u, err = antigravityUsage([]byte(`noise
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini models","buckets":[{"name":"5h","window":"5h","remaining_fraction":0.75,"reset_time":"2026-12-24T01:00:00Z"},{"window":"weekly","remaining_fraction":1,"disabled":true}]}]}}}`))
	check("antigravity", u, err, Usage{SignedIn: true, Windows: []Window{{"Gemini models", fiveHours, 25, at}}})
	u, err = antigravityUsage([]byte("Error: Please sign in to view account usage."))
	check("antigravity signed out", u, err, Usage{})
	if _, err = antigravityUsage([]byte("Error: no network\n")); err == nil || err.Error() != "no network" {
		t.Error(err)
	}
}

func TestSignIn(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	r, _ := Load(home)
	if _, err := r.SignIn("claude", false); err == nil {
		t.Error("signed in without a CLI")
	}
	os.WriteFile(filepath.Join(home, "claude"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(home, "agy"), []byte("#!/bin/sh\n"), 0o755)
	if got, _ := r.SignIn("claude", false); !slices.Equal(got[1:], []string{"auth", "login"}) {
		t.Errorf("%q", got)
	}
	if got, _ := r.SignIn("antigravity", true); !slices.Equal(got[1:], []string{"logout"}) {
		t.Errorf("%q", got)
	}
}
