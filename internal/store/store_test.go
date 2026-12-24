package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateRollsBackAndPersists(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(d *Data) error { d.Repos = append(d.Repos, &Repo{ID: "a", Name: "one"}); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(d *Data) error { d.Repos[0].Name = "changed"; return errors.New("no") }); err == nil {
		t.Fatal("error lost")
	}
	s, err = Open(home)
	if err != nil || len(s.data.Repos) != 1 || s.data.Repos[0].Name != "one" {
		t.Fatalf("%+v %v", s.data, err)
	}
	if st, _ := os.Stat(filepath.Join(home, "state.json")); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
}

func TestOldTeams(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "state.json"), []byte(`{"terminals":[{"id":"a","agent":"claude","team":[{"agent":"codex","model":"m"},{"agent":"gemini","model":"pro"}],"queued":{"text":"next","agent":"gemini","model":"pro"}}]}`), 0o600)
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	s.View(func(d *Data) {
		if q := d.Terminals[0].Queued; q == nil || q.Agent != "antigravity" || q.Model != "" || q.Text != "next" {
			t.Errorf("%+v", q)
		}
		if got := d.Terminals[0].Team; got[0] != (Member{Agent: "codex", Model: "m"}) || got[1] != (Member{Agent: "antigravity"}) {
			t.Errorf("%+v", got)
		}
	})
}
