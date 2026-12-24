package sys

import (
	"os"
	"path/filepath"
)

// Home is where Tengen keeps its data. The program was called Narwhal before.
// Whoever has data from then goes on with it where it is: the copies of files
// lie there, and the CLIs know their conversations by these paths.
func Home() (string, error) {
	for _, name := range []string{"TENGEN_HOME", "NARWHAL_HOME"} {
		if dir := os.Getenv(name); dir != "" {
			return filepath.Abs(dir)
		}
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir, before := filepath.Join(user, ".tengen"), filepath.Join(user, ".narwhal")
	if _, err := os.Stat(dir); err != nil {
		if _, err := os.Stat(before); err == nil {
			return before, nil
		}
	}
	return dir, nil
}
