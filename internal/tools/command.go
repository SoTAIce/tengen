package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const windows = runtime.GOOS == "windows"

// Command returns the start of the command line for a program in PATH, or nil.
func Command(home, name string) []string {
	path, err := exec.LookPath(name)
	if err != nil {
		if path = installedElsewhere(name); path == "" {
			return nil
		}
	} else if !windows {
		return []string{name}
	}
	return unwrap(home, path)
}

// npm makes a batch file for every command it installs on Windows. This is the
// line in it that starts the real program.
var shimTarget = regexp.MustCompile(`"%(?:~dp0|dp0%)\\([^"]+)"\s+%\*`)

// unwrap finds the program behind such a batch file. Batch files are never run
// themselves: cmd.exe would interpret the text of a task.
func unwrap(home, path string) []string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
	default:
		return []string{path}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	m := shimTarget.FindSubmatch(raw)
	if m == nil {
		return nil
	}
	dir := filepath.Dir(path)
	target := filepath.Join(dir, filepath.FromSlash(strings.ReplaceAll(string(m[1]), `\`, "/")))
	if _, err := os.Stat(target); err != nil {
		return nil
	}
	if strings.EqualFold(filepath.Ext(target), ".exe") {
		return []string{target}
	}
	for _, node := range []string{filepath.Join(dir, "node.exe"), nodePath(home)} {
		if _, err := os.Stat(node); err == nil {
			return []string{node, target}
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return nil
	}
	return []string{node, target}
}
