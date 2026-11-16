package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// List of the repos bm has been used in, kept in the user's config dir.
// "bm search --all" reads it.

func registryFile() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "branchmem", "repos"), nil
}

func (r *Repo) Register() {
	if r.Marker("registered") {
		return
	}
	file, err := registryFile()
	if err != nil {
		return
	}
	for _, p := range Registered() {
		if p == r.CommonDir {
			r.SetMarker("registered")
			return
		}
	}
	os.MkdirAll(filepath.Dir(file), 0o755)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if _, err := f.WriteString(r.CommonDir + "\n"); err == nil {
		r.SetMarker("registered")
	}
}

// Registered returns the git dirs from the list, minus repos that were
// deleted or have no notes left.
func Registered() []string {
	file, err := registryFile()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		if _, err := os.Stat(filepath.Join(l, "branchmem", "notes")); err == nil {
			out = append(out, l)
		}
	}
	return out
}

// RepoName turns /path/to/api/.git into "api".
func RepoName(commonDir string) string {
	name := filepath.Base(commonDir)
	if name == ".git" {
		name = filepath.Base(filepath.Dir(commonDir))
	}
	return strings.TrimSuffix(name, ".git")
}

// NoteFiles finds the notes files under a git dir. Returns the branch names
// sorted, and a map from branch to file.
func NoteFiles(commonDir string) ([]string, map[string]string) {
	root := filepath.Join(commonDir, "branchmem", "notes")
	files := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if strings.HasSuffix(d.Name(), ".assets") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".md") {
			rel, _ := filepath.Rel(root, p)
			if name := DecodeBranch(strings.TrimSuffix(rel, ".md")); name != NotesBranch {
				files[name] = p
			}
		}
		return nil
	})
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, files
}
