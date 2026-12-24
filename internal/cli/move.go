package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"narwhal/internal/move"
	"narwhal/internal/sys"
)

// cmdMove puts the data on another disk. The desktop program runs it in a
// window of its own, and asks to be started again afterwards.
func cmdMove(args []string) error {
	fl := flag.NewFlagSet("move", flag.ContinueOnError)
	transcripts := fl.Bool("transcripts", false, "also move what Claude Code, Codex and Antigravity keep of their conversations")
	then := fl.String("then", "", "a program to start afterwards")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() != 1 {
		return errors.New("usage: narwhal move [--transcripts] <folder>")
	}
	home, err := homeDir()
	if err != nil {
		return err
	}
	to, err := filepath.Abs(fl.Arg(0))
	if err != nil {
		return err
	}
	err = moveAll(home, to, *transcripts, *then != "")
	if *then == "" {
		return err
	}
	if err != nil {
		fmt.Printf("\n%v\n\nNothing is lost: what was not moved is where it was before.\nNarwhal starts again in 15 seconds.\n", err)
		time.Sleep(15 * time.Second)
	}
	return exec.Command(*then).Start()
}

func moveAll(home, to string, transcripts, wait bool) error {
	// The daemon and its window may need a moment to end.
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		lock, err := os.OpenFile(filepath.Join(home, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return err
		}
		err = sys.Lock(lock, false)
		lock.Close() // or the folder could not be moved
		if err == nil {
			break
		}
		if !wait || time.Now().After(end) {
			return errors.New("Narwhal is running, stop it first")
		}
	}
	for _, p := range move.Places(home) {
		target := filepath.Join(to, p.Name)
		if !p.Own && !transcripts || p.Real == target {
			continue
		}
		size, _ := move.Size(p.Path)
		fmt.Printf("%s (%d MB)\n  → %s\n", p.Path, size>>20, target)
		shown := time.Time{}
		err := move.Dir(p.Path, target, func(done, all int64) {
			if time.Since(shown) > 200*time.Millisecond || done == all {
				shown = time.Now()
				fmt.Printf("\r  %3d%%", done*100/max(all, 1))
			}
		})
		fmt.Println()
		if errors.Is(err, move.ErrLeftover) {
			fmt.Println(" ", err)
		} else if err != nil {
			return fmt.Errorf("%s stays where it is: %w", p.Path, err)
		}
	}
	fmt.Println("Done.")
	return nil
}
