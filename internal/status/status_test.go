package status

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func record(chunks ...string) []string {
	var got []string
	s := Scanner{}
	s.Events = Events{
		Report: func(r Report) {
			got = append(got, "report "+string(r.State)+" "+r.Kind+" "+r.ID+" "+r.Msg)
		},
		Query:       func() { got = append(got, "query") },
		Title:       func(t string) { got = append(got, "title "+t) },
		PromptStart: func() { got = append(got, "prompt") },
		Reset:       func() { got = append(got, "reset") },
		Bell:        func() { got = append(got, "bell") },
	}
	for _, c := range chunks {
		s.Write([]byte(c))
	}
	return got
}

func TestScannerSplitAtEveryByte(t *testing.T) {
	msg := base64.StdEncoding.EncodeToString([]byte("批准写入"))
	in := "hi\x1b]7501;?\x1b\\\x1b]0;标题\x07\x1b[31mred\x1b[0m" +
		"\x1b]7501;state=blocked:kind=permission:msg=" + msg + "\x1b\\" +
		"\x1b]133;A\x07\x07\x1bPq junk \x07 \x1b\\\x1bc"
	want := []string{"query", "title 标题", "report blocked permission  批准写入", "prompt", "bell", "reset"}
	if got := record(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("whole: %q", got)
	}
	if got := record(strings.Split(in, "")...); !reflect.DeepEqual(got, want) {
		t.Fatalf("runes: %q", got)
	}
	for i := range in {
		if got := record(in[:i], in[i:]); !reflect.DeepEqual(got, want) {
			t.Fatalf("split at %d: %q", i, got)
		}
	}
}

func TestScannerDropsOversizedOSC(t *testing.T) {
	got := record("\x1b]7501;state=working:msg=" + strings.Repeat("A", 1<<16) + "\x07\x1b]2;ok\x07")
	if want := []string{"title ok"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestParseBodyRejects(t *testing.T) {
	for _, body := range []string{"", "state=nope", "state=done:id=a b", "state=done:id=", "state=done:msg=!!!!x", "state=done:msg=Gw=="} {
		if r, _, ok := ParseBody(body); ok && body != "state=done:msg=!!!!x" {
			t.Errorf("%q accepted: %+v", body, r)
		}
	}
	r, _, ok := ParseBody("state=working:progress=40:kind=permission:future=x")
	if !ok || r.Progress != 40 || r.Kind != "" {
		t.Errorf("got %+v %v", r, ok)
	}
}

func TestRecords(t *testing.T) {
	var rs Records
	rs.Apply(Report{State: Working})
	rs.Apply(Report{ID: "a", State: Working})
	rs.Apply(Report{ID: "a/b", State: Working})
	if rs.ActiveChildren() != 2 {
		t.Fatal("children")
	}
	rs.Apply(Report{ID: "a", Clear: true})
	if rs.ActiveChildren() != 0 {
		t.Fatal("clear must remove descendants")
	}
	rs.EndProgram()
	if _, ok := rs.Root(); ok {
		t.Fatal("working must not outlive its program")
	}
	rs.Apply(Report{State: Done})
	rs.EndProgram()
	if r, ok := rs.Root(); !ok || r.State != Done {
		t.Fatal("done must outlive its program")
	}
}

func TestModePrefix(t *testing.T) {
	s := Scanner{}
	s.Write([]byte("\x1b[?1049;2004h\x1b[?25l"))
	if !s.Mode(2004) || s.Mode(25) {
		t.Fatal("modes")
	}
	if got := string(s.ModePrefix()); got != "\x1b[?25l\x1b[?1049h\x1b[?2004h" {
		t.Fatalf("%q", got)
	}
}
