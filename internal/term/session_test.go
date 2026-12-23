package term

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"narwhal/internal/status"
)

func start(t *testing.T, agent bool, script string) *Session {
	t.Helper()
	s, err := Start(Options{Argv: []string{"/bin/sh", "-c", script}, Dir: t.TempDir(), Env: os.Environ(), Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func TestOutputExitCodeAndReplay(t *testing.T) {
	t.Parallel()
	s := start(t, false, "echo hello; exit 7")
	<-s.Done()
	if i := s.Info(); !i.Exited || i.ExitCode != 7 {
		t.Fatalf("%+v", i)
	}
	v := s.Attach()
	defer v.Close()
	if !strings.Contains(string(v.Replay), "hello") {
		t.Fatalf("%q", v.Replay)
	}
	if _, open := <-v.Output; open {
		t.Fatal("output of an exited session must be closed")
	}
}

func TestAnswersProbeAndTracksReports(t *testing.T) {
	t.Parallel()
	// Prints the probe, reads the 11-byte start of the answer, then reports.
	s := start(t, true, `stty raw -echo; printf '\033]7501;?\033\\'; r=$(dd bs=1 count=10 2>/dev/null | od -An -c | tr -d ' \n'); printf 'got:%s' "$r"; printf '\033]7501;state=blocked:kind=permission\033\\'; sleep 30`)
	eventually(t, "blocked", func() bool {
		st := s.Info().Status
		return st.State == status.Blocked && st.Kind == "permission" && st.Reported
	})
	if !strings.Contains(s.Text(), "]7501;?") {
		t.Fatalf("probe not answered: %q", s.Text())
	}
}

func TestGuessesFromOutput(t *testing.T) {
	t.Parallel()
	s := start(t, true, "echo busy; sleep 30")
	eventually(t, "working", func() bool { return s.Info().Status.State == status.Working })
	eventually(t, "done after quiet", func() bool { return s.Info().Status.State == status.Done })
}

func TestSendTypesFirstLineAndPastesRest(t *testing.T) {
	t.Parallel()
	s := start(t, false, `stty raw -echo; printf '\033[?2004hready'; dd bs=1 count=32 2>/dev/null | od -An -c -v | tr -d ' \n'; sleep 30`)
	eventually(t, "ready", func() bool { return strings.Contains(s.Text(), "ready") })
	if err := s.Send("fix it\r\nline\x1b[201~two"); err != nil {
		t.Fatal(err)
	}
	want := `fixit033[200~\nline[201~two033[`
	eventually(t, "paste", func() bool { return strings.Contains(s.Text(), want) })
}

func TestOnlyOwnerRepliesAndResizes(t *testing.T) {
	t.Parallel()
	s := start(t, false, "stty raw -echo; echo ready; exec cat")
	eventually(t, "ready", func() bool { return strings.Contains(s.Text(), "ready") })
	a, b := s.Attach(), s.Attach()
	a.Resize(50, 20)
	a.Input([]byte("\x1b[1;2R"))
	b.Input([]byte("\x1b[3;4R"))
	a.Input([]byte("typed"))
	eventually(t, "typed", func() bool { v := s.Attach(); defer v.Close(); return strings.Contains(string(v.Replay), "typed") })
	v := s.Attach()
	if got := string(v.Replay); strings.Contains(got, "1;2R") || !strings.Contains(got, "3;4R") {
		t.Fatalf("%q", got)
	}
	if v.Cols != 120 {
		t.Fatal("a non-owner resized the terminal")
	}
	a.Focus()
	a.Resize(50, 20)
	if s.Attach().Cols != 50 {
		t.Fatal("the owner could not resize")
	}
}

func TestStopKillsStubbornGroup(t *testing.T) {
	t.Parallel()
	s := start(t, false, "trap '' HUP; echo ready; while :; do sleep 1; done")
	eventually(t, "ready", func() bool { return strings.Contains(s.Text(), "ready") })
	s.Stop()
	if !s.Info().Exited {
		t.Fatal("still running")
	}
}

func TestScrollbackIsBounded(t *testing.T) {
	t.Parallel()
	s := start(t, false, `printf '\033[?1049h'; head -c 6000000 /dev/zero | tr '\0' 'x' | fold -w 100; echo END`)
	<-s.Done()
	v := s.Attach()
	if n := len(v.Replay); n > scrollback+scrollback/4+100 {
		t.Fatalf("kept %d bytes", n)
	}
	if !strings.HasPrefix(string(v.Replay), "\x1b[?1049h") || !strings.Contains(string(v.Replay[len(v.Replay)-20:]), "END") {
		t.Fatal("modes or tail lost")
	}
}

func TestStripANSI(t *testing.T) {
	in := "\x1b]0;title\x07\x1b[1;31mred\x1b[0m\x1b[2Cfar\x1b[Cnear\r\n\x1b(B\x1bP+q\x1b\\中文"
	if got := StripANSI(in); got != "red  far near\n中文" {
		t.Fatalf("%q", got)
	}
}

func startTask(t *testing.T, script string, answered bool) *Session {
	t.Helper()
	s, err := Start(Options{Argv: []string{"/bin/sh", "-c", script}, Dir: t.TempDir(), Env: os.Environ(), Agent: true, Task: true,
		Answered: func() bool { return answered }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s
}

func TestTaskThatNeverBeginsNeedsAPerson(t *testing.T) {
	defer func(d time.Duration) { startGrace = d }(startGrace)
	startGrace = 400 * time.Millisecond
	login := startTask(t, `echo "Sign in to continue"; exec cat`, false)
	if st := login.Info().Status; st.State != status.Working {
		t.Errorf("while starting: %+v", st)
	}
	eventually(t, "sign-in needs a person", func() bool {
		st := login.Info().Status
		return st.State == status.Blocked && st.Kind == "setup"
	})
	// The installer reports work, then hands over with "clear".
	s := startTask(t, `printf '\033]7501;state=working\033\\'; sleep .6; printf '\033]7501;state=clear\033\\'; exec cat`, false)
	eventually(t, "waits again after the installer", func() bool { return s.Info().Status.Kind == "setup" })
	// Codex reports its trust question for a part of itself.
	c := startTask(t, `printf '\033]7501;state=blocked:kind=permission:id=startup/trust\033\\'; exec cat`, false)
	eventually(t, "trust question", func() bool { return c.Info().Status.Kind == "permission" })
	// An old version reports nothing, but its transcript has an answer.
	old := startTask(t, `echo hello; exec cat`, true)
	eventually(t, "old version is done", func() bool { return old.Info().Status.State == status.Done })
}

func TestStateFromTitle(t *testing.T) {
	title := func(s string) string { return "printf '\\033]0;" + s + "\\007'; " }
	s := startTask(t, title("◇  Ready (x)")+"sleep .3; "+title("✦  Working… (x)")+"sleep .3; "+title("✋  Action Required (x)")+"read a; "+title("◇  Ready (x)")+"exec cat", false)
	eventually(t, "action required", func() bool { return s.Info().Status.State == status.Blocked })
	s.write([]byte("\n"))
	eventually(t, "done", func() bool { return s.Info().Status.State == status.Done })
}

func TestSettleWaitsForAQuietScreen(t *testing.T) {
	s := start(t, true, `for i in 1 2 3 4 5; do echo loading; sleep .2; done; exec cat`)
	began := time.Now()
	if err := s.Settle(10 * time.Second); err != nil || time.Since(began) < 2*time.Second {
		t.Errorf("%v after %v", err, time.Since(began))
	}
	if err := start(t, true, `exit 1`).Settle(5 * time.Second); err == nil {
		t.Error("a dead program settled")
	}
}

func TestRestWithoutAnswerIsAQuestion(t *testing.T) {
	t.Parallel()
	var answered atomic.Bool
	s, err := Start(Options{Argv: []string{"/bin/sh", "-c", `printf '\033]0;◐ x\007'; sleep .3; printf '\033]0;✳ x\007'; read a; printf '\033]0;◐ x\007'; sleep .3; printf '\033]0;✳ x\007'; sleep 30`},
		Dir: t.TempDir(), Env: os.Environ(), Agent: true, Task: true, Answered: answered.Load})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	eventually(t, "question", func() bool { st := s.Info().Status; return st.State == status.Blocked && st.Kind == "question" })
	answered.Store(true)
	s.Send("yes")
	eventually(t, "done", func() bool { return s.Info().Status.State == status.Done })
	time.Sleep(3 * answerDelay)
	if st := s.Info().Status; st.State != status.Done {
		t.Errorf("%+v", st)
	}
}
