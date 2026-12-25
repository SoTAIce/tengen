package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"tengen/internal/store"
)

// backable is a team whose lead can fork as well.
func backable(t *testing.T, folder bool) *teamEnv {
	t.Helper()
	e := redoable(t, folder)
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		os.WriteFile(filepath.Join(bin, name), []byte(fakeRewinder), 0o755)
	}
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"claude":{"command":"%s/claude"},"codex":{"command":"%s/codex"}}}`, bin, bin)), 0o600)
	e.start()
	if err := e.hub.editTerminal(e.lead, func(t *store.Terminal) { t.Prompt = "echo hello" }); err != nil {
		t.Fatal(err)
	}
	if err := e.hub.Restart(e.lead, false); err != nil {
		t.Fatal(err)
	}
	e.answers(1)
	return e
}

// answers waits until the lead rests after so many requests.
func (e *teamEnv) answers(n int) {
	e.t.Helper()
	e.until(fmt.Sprint(n, " answers"), func(State) bool {
		x, _ := e.hub.view(e.lead)
		turns, _ := e.hub.Result(e.lead)
		return len(turns) == n && turns[n-1].Answer != "" && x.Status.State == "done"
	})
}

func (e *teamEnv) moments() (out []Moment) {
	e.t.Helper()
	e.must("GET", "/api/workspaces/"+e.ws.ID+"/moments", nil, &out)
	return
}

// moment finds the latest one of a kind that a helper has.
func (e *teamEnv) moment(kind, helper string) string {
	e.t.Helper()
	for _, m := range e.moments() {
		if m.Kind == kind && m.Helper == helper {
			return m.Mark
		}
	}
	e.t.Fatalf("no %s of %s in %+v", kind, helper, e.moments())
	return ""
}

func (e *teamEnv) backView(mark string) (v BackView) {
	e.t.Helper()
	e.must("GET", "/api/workspaces/"+e.ws.ID+"/back?mark="+mark, nil, &v)
	return
}

func (e *teamEnv) goBack(to BackTo) error {
	return e.call("POST", "/api/workspaces/"+e.ws.ID+"/back", to, nil)
}

func (e *teamEnv) mustGo(to BackTo) {
	e.t.Helper()
	to.Stop = true
	if err := e.goBack(to); err != nil {
		e.t.Fatal(err)
	}
}

// whole is all that a team has.
func (e *teamEnv) whole() string {
	e.t.Helper()
	b := &backEnv{e.env, e.ws, e.data}
	out := b.files() + "\n" + e.talk(e.lead)
	for _, t := range e.hub.crewOf(e.lead) {
		w := e.copyOf(t.ID)
		out += fmt.Sprintf("\n%s from %.7s merged %.7s took %d\n%s", t.Name, w.From, w.Merged, len(w.Took), e.all(t.ID))
	}
	return out
}

func (e *teamEnv) crew() string {
	var out []string
	for _, t := range e.hub.crewOf(e.lead) {
		s := t.Name
		if e.hub.isActive(t.ID) {
			s += "*"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (e *teamEnv) copies() int {
	all, _ := filepath.Glob(filepath.Join(e.home, "worktrees", "*", "*"))
	return len(all)
}

// paid is what all have used, with what was put away.
func (e *teamEnv) paid() (n int) {
	e.t.Helper()
	for _, x := range append(e.hub.crewOf(e.lead), must(e.hub.terminal(e.lead))) {
		for _, y := range must(e.hub.Result(x.ID)) {
			if y.Tokens != nil {
				n += y.Tokens.In
			}
		}
		if v, _ := e.hub.view(x.ID); v.Spent != nil {
			n += v.Spent.In
		}
	}
	return
}

func (e *teamEnv) same(what, got, want string) {
	e.t.Helper()
	if got != want {
		e.t.Errorf("%s:\n%s\n--- want ---\n%s", what, got, want)
	}
}

const twice = "echo two >> two.txt; sleep 1; echo two >> two.txt; echo did two"

func TestTeamBack(t *testing.T) {
	for _, folder := range []bool{false, true} {
		t.Run(fmt.Sprint("folder=", folder), func(t *testing.T) { testTeamBack(t, folder) })
	}
}

func testTeamBack(t *testing.T, folder bool) {
	e := backable(t, folder)
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	two := e.begin(ToolArgs{Task: twice, Name: "two"})
	e.until("it works", func(State) bool { return exists(e.copyOf(two).Path, "two.txt") })
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.ok("did two", "wait", ToolArgs{})
	e.ok("two.txt", "merge", ToolArgs{Helper: two})
	three := e.begin(ToolArgs{Task: "echo three > three.txt; echo did three", Name: "three"})
	e.ok("did three", "wait", ToolArgs{})
	first, begun := e.all(one), e.moment("done", one)
	was, paid, there := e.whole(), e.paid(), e.copyOf(three)

	var kinds []string
	for _, m := range e.moments() {
		kinds = append(kinds, m.Kind)
	}
	e.same("moments", fmt.Sprint(kinds), "[done merge done merge done you]")
	at := e.moment("merge", one)
	if v := e.backView(at); !v.Team || v.Files != 1 || fmt.Sprint(v.Keep, v.Again, v.Away) != "[one] [two] [three]" || v.Working || v.Spend == 0 {
		t.Errorf("%+v", v)
	}
	e.mustGo(BackTo{Mark: at})
	e.same("crew", e.crew(), "one two*")
	e.same("one", e.all(one), first)
	if exists(e.ws.Path, "two.txt") || !exists(e.ws.Path, "one.txt") || !exists(there.Path, "three.txt") {
		t.Error("wrong files")
	}
	e.answers(1) // the news woke it up, which does not count as a request
	text := ""
	for _, x := range must(e.hub.present(must(e.hub.terminal(e.lead)))) { // it may have been told other things as well
		if strings.Contains(x.Ask, "back to an earlier moment") {
			text = x.Ask
		}
	}
	has(t, text, "back to an earlier moment", one+", one (codex small): has finished", two+", two (codex small): at work", "!three", "The lead has taken its files over.")
	e.refused("was started for this already", "start", ToolArgs{Agent: "codex", Task: twice, Name: "two"})
	has(t, e.rests(two, "did two"), "!did three", "!Its answer:\nold")
	e.ok("two.txt", "merge", ToolArgs{Helper: two})
	e.has(e.ws.Path, "two.txt", "two\ntwo\n") // and not on top of what was there
	// Its conversation goes on, which must not be seen on the shelf.
	e.ok("goes on", "message", ToolArgs{Helper: one, Message: "echo again"})
	e.rests(one, "again")
	now := e.whole()
	if n := e.paid(); n <= paid {
		t.Errorf("paid %d, and before %d", n, paid)
	}

	// There and back again, as often as one likes.
	for range 2 {
		paid := e.paid()
		e.mustGo(BackTo{})
		e.same("what was before", e.whole(), was)
		if n := e.paid(); n != paid {
			t.Errorf("paid %d, and before %d", n, paid)
		}
		e.mustGo(BackTo{})
		e.same("what is now", e.whole(), now)
		if n := e.paid(); n != paid {
			t.Errorf("paid %d, and before %d", n, paid)
		}
	}
	// A new way back leaves behind what cannot come back any more.
	if n := e.copies(); n != 4 {
		t.Errorf("%d copies", n)
	}
	e.mustGo(BackTo{Mark: begun})
	e.same("crew", e.crew(), "one")
	if exists(e.ws.Path, "one.txt") {
		t.Error("it was not merged then")
	}
	has(t, e.ok("old", "wait", ToolArgs{}), "one.txt (")
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	if n := e.copies(); n != 3 || exists(there.Path, "three.txt") {
		t.Errorf("%d copies", n)
	}
	e.ok("goes on", "message", ToolArgs{Helper: one, Message: "cat one.txt; echo more > more.txt"})
	has(t, e.rests(one, "old"), "more.txt (")
	e.must("DELETE", "/api/workspaces/"+e.ws.ID+"?force=1", nil, nil)
	if n := e.copies(); n != 0 {
		t.Errorf("%d copies are left behind", n)
	}
	if refs := gitOr(e, folder); refs != "" {
		t.Log(refs)
	}
}

// The lead is in the middle of its request, as it always is in truth.
func TestTeamBackInTheMiddle(t *testing.T) {
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprint("first=", first), func(t *testing.T) {
			e := backable(t, true)
			os.WriteFile(filepath.Join(e.data, "lead"), []byte(fmt.Sprintf(`call() { curl -s -H 'Authorization: Bearer %s' -d "$2" %s/api/terminals/$TENGEN_TERMINAL_ID/tools/$1; }
start() { call start "{\"agent\":\"codex\",\"name\":\"$1\",\"task\":\"$2\"}" | grep -oE 'helper.[0-9a-f]+' | cut -c8-; }
if [ ! -e $DATA/again ]; then
  touch $DATA/again
  a=$(start one "echo 1 > one.txt; echo one"); b=$(start two "sleep 1.5; echo 2 > two.txt; echo two")
  echo mine > mine.txt; call wait '{}' > /dev/null; call merge "{\"helper\":\"$a\"}" > /dev/null
  echo late >> mine.txt; call wait '{}' > /dev/null; call merge "{\"helper\":\"$b\"}" > /dev/null
  echo "all is there"
else
  b=$(call brief '{}' | grep -oE '[0-9a-f]{8}, two' | cut -c1-8)
  call wait '{}' > /dev/null; call merge "{\"helper\":\"$b\"}" > /dev/null; echo "went on with $(cat mine.txt)"
fi
`, token, e.url)), 0o644)
			ask := "echo hello"
			if first {
				ask = ". $DATA/lead"
				if err := e.hub.editTerminal(e.lead, func(t *store.Terminal) { t.Prompt = ask }); err != nil {
					t.Fatal(err)
				}
				if err := e.hub.Restart(e.lead, false); err != nil {
					t.Fatal(err)
				}
				e.answers(1)
			} else {
				ask = ". $DATA/lead"
				if err := e.hub.Say(e.ws.ID, store.Message{Text: ask}); err != nil {
					t.Fatal(err)
				}
				e.answers(2)
			}
			was := e.whole()
			crew := e.hub.crewOf(e.lead)
			if len(crew) != 2 {
				t.Fatal(was)
			}
			var kinds []string
			for _, m := range e.moments() {
				if m.Kind != "you" {
					kinds = append(kinds, m.Kind)
				}
			}
			e.same("moments", fmt.Sprint(kinds), "[merge done merge done]")
			at := e.moment("merge", crew[0].ID)
			e.mustGo(BackTo{Mark: at})
			e.same("crew", e.crew(), "one two*")
			e.has(e.ws.Path, "mine.txt", "mine\n")
			n := 2
			if first {
				n = 1
			}
			e.answers(n)
			turns := must(e.hub.Result(e.lead))
			e.same("answer", turns[n-1].Ask+": "+turns[n-1].Answer, ask+": went on with mine")
			e.has(e.ws.Path, "two.txt", "2\n")
			e.same("crew", e.crew(), "one two")
			// The moment is still there, and that of the way back too.
			if got := e.moment("merge", crew[0].ID); got != at {
				t.Error("another moment")
			}
			e.mustGo(BackTo{})
			e.same("what was before", e.whole(), was)
		})
	}
}

// Before a message of the user all goes back as well, and whoever was at work
// begins again without waiting for the lead.
func TestTeamBackBeforeMessage(t *testing.T) {
	e := backable(t, true)
	one := e.begin(ToolArgs{Task: "echo 1 >> one.txt; sleep 1.5; echo did one", Name: "one"})
	e.until("it works", func(State) bool { return exists(e.copyOf(one).Path, "one.txt") })
	if err := e.hub.Say(e.ws.ID, store.Message{Text: "echo what else"}); err != nil {
		t.Fatal(err)
	}
	e.answers(2)
	two := e.begin(ToolArgs{Task: "echo two", Name: "two"})
	e.until("both", func(State) bool { return !e.hub.isActive(one) && !e.hub.isActive(two) })
	x := must(e.hub.Result(e.lead))[1]
	e.mustGo(BackTo{Terminal: e.lead, Turn: x.ID}) // the files go with it, whatever is asked for
	e.same("crew", e.crew(), "one*")
	if n := len(must(e.hub.Result(e.lead))); n != 1 {
		t.Error(n, "requests")
	}
	has(t, e.rests(one, "did one"), "!two")
	e.has(e.copyOf(one).Path, "one.txt", "1\n")
	if n := len(must(e.hub.Result(one))); n != 1 {
		t.Error(n, "answers")
	}
	// Before the first message there was nobody.
	e.mustGo(BackTo{Terminal: e.lead, Turn: must(e.hub.Result(e.lead))[0].ID, Files: true})
	if e.crew() != "" || !must(e.hub.terminal(e.lead)).Fresh {
		t.Error(e.crew())
	}
	e.mustGo(BackTo{})
	e.same("crew", e.crew(), "one")
}

func (e *teamEnv) deepTask() string {
	return fmt.Sprintf(`call() { curl -s -H 'Authorization: Bearer %s' -d "$2" %s/api/terminals/$TENGEN_TERMINAL_ID/tools/$1; }; `, token, e.url) +
		`s=$(call start '{"agent":"codex","name":"deep","task":"cat $DATA/v > deep.txt; echo deep"}'); id=$(echo "$s" | grep -oE 'helper.[0-9a-f]+' | cut -c8-); call wait '{}' >/dev/null; call merge "{\"helper\":\"$id\"}" >/dev/null; while test -e $DATA/hold; do sleep .1; done; cat deep.txt`
}

func (e *teamEnv) nested() {
	e.t.Helper()
	if err := e.hub.editTerminal(e.lead, func(t *store.Terminal) { t.Levels = 2 }); err != nil {
		e.t.Fatal(err)
	}
}

// Who is at work begins again without the helpers that it had for that.
func TestTeamBackNested(t *testing.T) {
	e := backable(t, true)
	e.nested()
	hold := filepath.Join(e.data, "hold")
	put(t, "", hold)
	mid := e.begin(ToolArgs{Name: "mid", Task: e.deepTask()})
	e.until("deep is merged", func(State) bool { return exists(e.copyOf(mid).Path, "deep.txt") })
	deep := e.hub.crewOf(mid)[0].ID
	one := e.begin(ToolArgs{Name: "one", Task: "echo one"})
	e.ok("Its answer:\none", "wait", ToolArgs{})
	os.Remove(hold)
	e.ok("old", "wait", ToolArgs{})
	was := e.whole()
	at := e.moment("done", one)
	if v := e.backView(at); fmt.Sprint(v.Keep, v.Again, v.Away) != "[one] [mid] [deep]" {
		t.Errorf("%+v", v)
	}
	e.now("new")
	e.mustGo(BackTo{Mark: at})
	e.rests(mid, "new")
	if x := e.hub.crewOf(mid); len(x) != 1 || x[0].ID == deep {
		t.Errorf("%+v", x)
	}
	e.has(e.copyOf(mid).Path, "deep.txt", "new\n")
	e.mustGo(BackTo{})
	e.same("what was before", e.whole(), was)
}

// What was put away because somebody did a piece again comes back if that was
// after the moment.
func TestTeamBackBeforeRedo(t *testing.T) {
	e := backable(t, true)
	e.nested()
	mid := e.begin(ToolArgs{Name: "mid", Task: e.deepTask()})
	e.ok("old", "wait", ToolArgs{})
	e.ok("deep.txt", "merge", ToolArgs{Helper: mid})
	first, deep, at := e.whole(), e.hub.crewOf(mid)[0].ID, e.moment("merge", mid)
	paid := e.paid()
	e.now("new")
	e.mustRedo(mid, 0, RedoTo{})
	e.rests(mid, "new")
	e.ok("deep.txt", "merge", ToolArgs{Helper: mid})
	e.answers(2) // the lead was told that something was done again
	was := e.whole()

	e.mustGo(BackTo{Mark: at})
	e.same("helpers", fmt.Sprint(e.hub.crewOf(mid)[0].ID, len(e.hub.crewOf(e.lead))), fmt.Sprint(deep, 2))
	e.answers(1)
	now := e.whole()
	e.same("files", now[:strings.Index(now, "hello ->")], first[:strings.Index(first, "hello ->")])
	e.same("mid", e.all(mid), first[strings.Index(first, "\na.txt")+1:][:len(e.all(mid))])
	if err := e.redo(mid, -1, RedoTo{}); err == nil {
		t.Error("nothing of it was done again by then")
	}
	if n := e.paid(); n <= paid {
		t.Errorf("paid %d, and before %d", n, paid)
	}
	e.mustGo(BackTo{})
	e.same("what was before", e.whole(), was)
	e.mustRedo(mid, -1, RedoTo{}) // which can come back here
	e.same("helpers", fmt.Sprint(e.hub.crewOf(mid)[0].ID, len(e.hub.crewOf(e.lead))), fmt.Sprint(deep, 2))
	e.has(e.ws.Path, "deep.txt", "old\n")
	e.has(e.copyOf(deep).Path, "deep.txt", "old\n")
	e.must("DELETE", "/api/workspaces/"+e.ws.ID+"?force=1", nil, nil)
	if n := e.copies(); n != 0 {
		t.Errorf("%d copies are left behind", n)
	}
}

// Whoever works when all goes back does not go on when that is undone. Its lead
// is told.
func TestTeamBackAtWork(t *testing.T) {
	e := backable(t, false)
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	two := e.begin(ToolArgs{Task: "slow", Name: "two"})
	three := e.begin(ToolArgs{Task: "slow", Name: "three"})
	e.until("they work", func(State) bool { return len(e.talk(two)) > 0 && len(e.talk(three)) > 0 })
	to := BackTo{Mark: e.moment("done", one)}
	if err := e.goBack(to); err == nil || !strings.Contains(err.Error(), "at work") {
		t.Error(err)
	}
	// If something fails, they are stopped, and nothing else has changed.
	put(t, "", e.data, "nofork")
	e.ok("goes on", "message", ToolArgs{Helper: one, Message: "echo more"})
	e.until("one", func(State) bool { return !e.hub.isActive(one) })
	was := e.whole()
	to.Stop = true
	if err := e.goBack(to); err == nil || !strings.Contains(err.Error(), "one could not go back") {
		t.Fatal(err)
	}
	e.same("nothing", e.whole(), was)
	news := e.ok("more", "wait", ToolArgs{})
	has(t, news, "stopped helper "+two, "stopped helper "+three)
	os.Remove(filepath.Join(e.data, "nofork"))

	e.ok("goes on", "message", ToolArgs{Helper: three, Message: "slow"})
	e.until("it works", func(State) bool { return strings.Count(e.talk(three), "slow") == 2 })
	e.mustGo(to)
	e.same("crew", e.crew(), "one")
	if v := e.backView(""); !v.Rests || fmt.Sprint(v.Return) != "[two three]" {
		t.Errorf("%+v", v)
	}
	e.mustGo(BackTo{})
	e.same("crew", e.crew(), "one two three")
	news = e.ok("three", "wait", ToolArgs{})
	has(t, news, "Helper "+three+" (codex, three) was interrupted: "+wentBack, "!"+two+" (codex, two) was interrupted")
	e.ok("goes on", "message", ToolArgs{Helper: three, Message: "echo at last"})
	e.rests(three, "at last")
}

// The team goes back to the lead that it had.
func TestTeamBackToAnotherLead(t *testing.T) {
	e := backable(t, true)
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	at := e.moment("done", one)
	before := e.lead
	if err := e.hub.Say(e.ws.ID, store.Message{Text: "echo taken over", Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	e.until("another lead", func(State) bool { return len(e.hub.talkers(e.ws.ID)) == 2 })
	e.lead = e.hub.talkers(e.ws.ID)[1].ID
	e.answers(1)
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	two := e.begin(ToolArgs{Task: "echo two", Name: "two"})
	e.rests(two, "two")
	was, now := e.whole(), e.lead
	merged := e.moment("merge", one)

	e.mustGo(BackTo{Mark: at})
	e.lead = before
	e.same("crew", e.crew(), "one")
	what := ""
	for _, e := range must(e.hub.terminal(before)).Log {
		if e.Kind != "gate" { // which depends on who of them is done first
			what += e.Kind + " "
		}
	}
	e.same("what is known of it", what, "start done ")
	if x := e.hub.talkers(e.ws.ID); len(x) != 1 || !isLead(x[0]) {
		t.Errorf("%+v", x)
	}
	has(t, e.ok("old", "wait", ToolArgs{}), "one.txt (")
	e.mustGo(BackTo{})
	e.lead = now
	e.same("what was before", e.whole(), was)
	e.mustGo(BackTo{Mark: merged})
	e.same("crew", e.crew(), "one")
	if x := e.hub.talkers(e.ws.ID); len(x) != 2 || x[1].ID != now {
		t.Errorf("%+v", x)
	}
}

// If its CLI cannot go back, the lead is told in words what was said.
func TestTeamBackInWords(t *testing.T) {
	e := backable(t, true)
	if err := e.hub.Say(e.ws.ID, store.Message{Text: "echo first", Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	e.until("another lead", func(State) bool { return len(e.hub.talkers(e.ws.ID)) == 2 })
	e.lead = e.hub.talkers(e.ws.ID)[1].ID
	e.answers(1)
	one := e.begin(ToolArgs{Task: "echo 1", Name: "one"})
	e.ok("1", "wait", ToolArgs{})
	at := e.moment("done", one)
	if err := e.hub.Say(e.ws.ID, store.Message{Text: "echo second"}); err != nil {
		t.Fatal(err)
	}
	e.answers(2)
	put(t, "", e.data, "nofork")
	if err := e.goBack(BackTo{Mark: at, Stop: true}); err == nil || !strings.Contains(err.Error(), "could not go back in its conversation") {
		t.Fatal(err)
	}
	e.mustGo(BackTo{Mark: at, Text: true})
	e.until("a new lead", func(State) bool { return len(e.hub.talkers(e.ws.ID)) == 3 })
	x := e.hub.talkers(e.ws.ID)[2]
	e.same("crew", fmt.Sprint(len(e.hub.helpers(x.ID)), len(x.Team), len(x.Log)), "1 1 2")
	has(t, x.Prompt, "back to an earlier moment", "echo first", "!echo second")
}

// settled waits until the lead has read all news, and tells how things are.
func (e *teamEnv) settled() string {
	e.t.Helper()
	was, since := e.whole(), time.Now()
	for end := since.Add(15 * time.Second); time.Since(since) < 4*wakeAfter; time.Sleep(50 * time.Millisecond) {
		if now := e.whole(); now != was {
			was, since = now, time.Now()
		}
		if time.Now().After(end) {
			e.t.Fatal("it never settles")
		}
	}
	return was
}

func TestTeamBackInterrupted(t *testing.T) {
	e := backable(t, false)
	e.nested()
	mid := e.begin(ToolArgs{Name: "mid", Task: e.deepTask()})
	e.ok("old", "wait", ToolArgs{})
	e.ok("deep.txt", "merge", ToolArgs{Helper: mid})
	at := e.moment("merge", mid)
	e.now("new")
	e.mustRedo(mid, 0, RedoTo{})
	e.rests(mid, "new")
	was, h := e.settled(), e.hub
	w, err := h.findWay(e.ws.ID, BackTo{Mark: at})
	if err != nil || len(w.lent) != 1 {
		t.Fatal(w, err)
	}
	places := must(h.markPlaces(e.ws.ID, "s", time.Minute))
	c := e.copyOf(mid)
	places[c.ID] = must(h.markPlace(c, "s", time.Minute))
	if err := h.marks.begin(e.ws.ID, going{ID: "s", Before: places, Lent: lentIDs(w.lent)}); err != nil {
		t.Fatal(err)
	}
	if err := h.lend(w.lent); err != nil {
		t.Fatal(err)
	}
	if err := h.turnBack(w.places, nil); err != nil || e.whole() == was {
		t.Fatal(err)
	}
	h.Close()
	e.start()
	<-e.hub.marks.mended
	e.same("as if nothing had happened", e.whole(), was)
	e.mustGo(BackTo{Mark: at})
	e.same("crew", e.crew(), "mid deep")

	// All was done but the last bit.
	h = e.hub
	ws, _, _ := h.workspace(e.ws.ID)
	next, crew := h.marks.of(e.ws.ID), h.marks.of(c.ID)
	known := next.Shelf.Known[c.ID]
	h.marks.edit(c.ID, func(y *history) { *y = known })
	h.marks.edit(e.ws.ID, func(y *history) { *y = history{Marks: next.Shelf.Marks} })
	h.marks.begin(e.ws.ID, going{ws.Back, next.Shelf.Places, next, map[string]history{c.ID: crew}, nil})
	h.Close()
	e.start()
	<-e.hub.marks.mended
	e.same("crew", e.crew(), "mid deep")
	e.mustGo(BackTo{})
	e.same("what was before", e.whole(), was)
}

func TestTeamBackRefused(t *testing.T) {
	e := backable(t, true)
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	at := e.moment("done", one)
	if err := e.goBack(BackTo{Mark: "x"}); err == nil || !strings.Contains(err.Error(), "not in the conversation any more") {
		t.Error(err)
	}
	two := e.begin(ToolArgs{Task: "echo two", Name: "two"})
	e.rests(two, "two")
	// Someone of whom nothing is known, as from before there were marks.
	id := e.ws.ID
	e.hub.marks.edit(id, func(x *history) {
		x.Marks = slices.Clone(x.Marks)
		for i, m := range x.Marks {
			if m.Helper == two {
				y := *m
				y.Crew = y.Crew[1:]
				x.Marks[i] = &y
			}
		}
	})
	if err := e.goBack(BackTo{Mark: e.moment("done", two)}); err == nil || !strings.Contains(err.Error(), "how the team was") {
		t.Error(err)
	}
	// Only so many are kept.
	e.hub.marks.edit(id, func(x *history) {
		for i := range maxNodes - 2 {
			x.Marks = append(x.Marks, &Mark{ID: fmt.Sprint("m", i), Kind: "done", Terminal: e.lead, At: time.Now()})
		}
	})
	e.ok("goes on", "message", ToolArgs{Helper: two, Message: "echo again"})
	e.rests(two, "again")
	n := 0
	for _, m := range e.hub.marks.of(id).Marks {
		if m.ID == at {
			t.Error("the oldest is still there")
		}
		if m.Kind != "" {
			n++
		}
	}
	if n != maxNodes {
		t.Error(n)
	}
}

// What was applied has to be taken back first.
func TestTeamBackBehindApplied(t *testing.T) {
	e := backable(t, true)
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	at := e.moment("done", one)
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.accept(e.ws.ID, true)
	e.has(e.dir, "one.txt", "old\n")
	if v := e.backView(at); !v.Applied {
		t.Errorf("%+v", v)
	}
	if err := e.goBack(BackTo{Mark: at, Stop: true}); err == nil || !strings.Contains(err.Error(), "applied") {
		t.Error(err)
	}
	e.mustGo(BackTo{Mark: at, Undo: true})
	if exists(e.dir, "one.txt") || exists(e.ws.Path, "one.txt") {
		t.Error("it is still there")
	}
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.accept(e.ws.ID, true)
	e.has(e.dir, "one.txt", "old\n")
}

func TestTeamBackInSeveralRepos(t *testing.T) {
	e := backable(t, false)
	second := e.another("second")
	side := must(e.hub.AddSide(e.ws.ID, second.ID))
	one := e.begin(ToolArgs{Task: "echo a > one.txt; echo did one", Name: "one", Repo: filepath.Base(e.dir)})
	e.rests(one, "did one")
	two := e.begin(ToolArgs{Task: "echo b > two.txt; echo did two", Name: "two", Repo: "second"})
	e.rests(two, "did two")
	e.ok("two.txt", "merge", ToolArgs{Helper: two})
	at := e.moment("merge", two)
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	put(t, "x\n", side.Path, "b.txt")
	three := e.begin(ToolArgs{Task: "echo c > three.txt; echo did three", Name: "three", Repo: "second"})
	e.rests(three, "did three")
	e.ok("three.txt", "merge", ToolArgs{Helper: three})
	was := e.whole()
	if v := e.backView(at); v.Files != 3 || fmt.Sprint(v.Keep, v.Away) != "[one two] [three]" {
		t.Errorf("%+v", v)
	}
	e.mustGo(BackTo{Mark: at})
	if exists(e.ws.Path, "one.txt") || !exists(side.Path, "two.txt") || exists(side.Path, "three.txt") || read(t, side.Path, "b.txt") == "x\n" {
		t.Error("wrong files")
	}
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.mustGo(BackTo{})
	e.same("what was before", e.whole(), was)
	if !exists(side.Path, "three.txt") || read(t, side.Path, "b.txt") != "x\n" {
		t.Error("wrong files")
	}
}
