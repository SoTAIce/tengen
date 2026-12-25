package server

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"tengen/internal/sys"
)

type Folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Git  bool   `json:"git"`
}

type FolderList struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Parent   string   `json:"parent"`   // empty at the top
	TooBroad bool     `json:"tooBroad"` // cannot be added itself
	Folders  []Folder `json:"folders"`
}

// allDrives stands for the list of drives, one level above C:\.
const allDrives = "/"

// Folders lists the folders inside path, so that the user can pick one. It
// starts at the user's home folder and leaves out hidden folders.
func (h *Hub) Folders(path string) (*FolderList, error) {
	if path == "" {
		var err error
		if path, err = os.UserHomeDir(); err != nil {
			return nil, err
		}
	}
	if path != allDrives && !filepath.IsAbs(path) {
		return nil, errors.New("give the full path of the folder")
	}
	if drives := sys.Drives(); path == allDrives && drives != nil {
		out := &FolderList{Name: "", Path: "", TooBroad: true, Folders: []Folder{}}
		for _, d := range drives {
			out.Folders = append(out.Folders, Folder{Name: d, Path: d})
		}
		return out, nil
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := &FolderList{Name: filepath.Base(path), Path: path, Folders: []Folder{}}
	if up := filepath.Dir(path); up != path {
		out.Parent = up
	} else if out.Name = path; sys.Drives() != nil {
		out.Parent = allDrives
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		out.TooBroad = h.tooBroad(real)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(path, e.Name())
		if sys.Hidden(full) {
			continue
		}
		if !e.IsDir() {
			if e.Type()&os.ModeSymlink == 0 {
				continue
			}
			if info, err := os.Stat(full); err != nil || !info.IsDir() {
				continue
			}
		}
		_, err := os.Lstat(filepath.Join(full, ".git"))
		out.Folders = append(out.Folders, Folder{e.Name(), full, err == nil})
	}
	slices.SortFunc(out.Folders, func(a, b Folder) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}
