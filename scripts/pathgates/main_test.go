package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/more-than-code/bot-control-plane"

// repoRoot is two folders up from this package, so the tests also run on a
// tree without git, such as git archive of a version commit.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func loadRepoMap(t *testing.T) (Map, string) {
	t.Helper()
	root := repoRoot(t)
	m, err := LoadMap(filepath.Join(root, MapFile))
	if err != nil {
		t.Fatal(err)
	}
	return m, root
}

// trackedFiles lists the repository's files: git ls-files in a checkout,
// otherwise every file under root (a git archive holds only tracked files).
func trackedFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		cmd := exec.Command("git", "ls-files")
		cmd.Dir = root
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git ls-files: %v", err)
		}
		files = strings.Split(strings.TrimSpace(string(out)), "\n")
	} else {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(root, p)
			files = append(files, filepath.ToSlash(rel))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) < 100 {
		t.Fatalf("found %d files; want the whole repository", len(files))
	}
	return files
}

// Every tracked file belongs to a group, so a new folder must be placed in
// the map (a file in no group would run every check).
func TestEveryTrackedFileInAGroup(t *testing.T) {
	m, root := loadRepoMap(t)
	for _, f := range trackedFiles(t, root) {
		if len(m.GroupsOf(f)) == 0 {
			t.Errorf("%s is in no group of %s: add it to the group whose checks read it, or to all", f, MapFile)
		}
	}
}

// A file in two groups skips a check when either group allows it, so an
// overlap must not hide a check: groups that share a file share a skip list.
func TestNoFileInGroupsWithDifferentSkips(t *testing.T) {
	m, root := loadRepoMap(t)
	skips := map[string][]string{}
	for _, g := range m.Groups {
		skips[g.Name] = g.Skip
	}
	for _, f := range trackedFiles(t, root) {
		groups := m.GroupsOf(f)
		for _, g := range groups[min(1, len(groups)):] {
			if !slices.Equal(skips[g], skips[groups[0]]) {
				t.Errorf("%s is in groups %v, which skip different checks: keep it in one group", f, groups)
			}
		}
	}
}

// A glob that matches no tracked file has gone stale.
func TestEveryGlobMatchesATrackedFile(t *testing.T) {
	m, root := loadRepoMap(t)
	files := trackedFiles(t, root)
	for _, g := range m.Groups {
		for _, glob := range slices.Concat(g.Paths, g.Except) {
			if !slices.ContainsFunc(files, func(f string) bool { return Match(glob, f) }) {
				t.Errorf("group %s: %q matches no tracked file", g.Name, glob)
			}
		}
	}
}

// goListFiles returns, relative to root, the Go and embedded files of this
// module's packages that the go list arguments name.
func goListFiles(t *testing.T, root string, args ...string) []string {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-json"}, args...)...)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %v: %v", args, err)
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	var files []string
	for {
		var p struct {
			Dir, ImportPath                                string
			Module                                         *struct{ Path string }
			GoFiles, TestGoFiles, XTestGoFiles, EmbedFiles []string
		}
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if p.Module == nil || p.Module.Path != module || strings.HasSuffix(p.ImportPath, ".test") {
			continue
		}
		rel, err := filepath.Rel(root, p.Dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range slices.Concat(p.GoFiles, p.TestGoFiles, p.XTestGoFiles, p.EmbedFiles) {
			files = append(files, filepath.ToSlash(filepath.Join(rel, f)))
		}
	}
	if len(files) == 0 {
		t.Fatalf("go list %v found no files", args)
	}
	return files
}

// The db check reads every package the db tests import: none of their files
// may sit in a group that skips db.
func TestDBCheckReadsNoFileItMaySkip(t *testing.T) {
	m, root := loadRepoMap(t)
	for _, f := range goListFiles(t, root, "-deps", "-test", "./api/internal/db/") {
		if !slices.Contains(m.Decide([]string{f}), "db") {
			t.Errorf("%s is read by the db tests but its group skips db", f)
		}
	}
}

// The console tests read these files outside console/.
func TestConsoleCheckReadsNoFileItMaySkip(t *testing.T) {
	m, _ := loadRepoMap(t)
	for _, f := range []string{"CHANGELOG.md", "api/internal/api/problems.go", "console/package.json"} {
		if !slices.Contains(m.Decide([]string{f}), "console") {
			t.Errorf("%s is read by the console tests but its group skips console", f)
		}
	}
}

func TestDecide(t *testing.T) {
	m, _ := loadRepoMap(t)
	all := []string{"go", "db", "console"}
	cases := []struct {
		name  string
		files []string
		want  []string
	}{
		{"empty diff", nil, all},
		{"docs only", []string{"docs/spec-secret-reveal.md", "AGENTS.md", ".agents/skills/deploybot-mcp-tool/SKILL.md"}, nil},
		{"changelog", []string{"CHANGELOG.md"}, all},
		{"console only", []string{"console/src/app.css", "console/tests/phone.test.ts"}, []string{"console"}},
		{"console fixture", []string{"console/docs/examples/v1.9-files.json"}, []string{"console"}},
		{"api fixture", []string{"api/docs/examples/v1.9-files.json"}, []string{"go", "db"}},
		{"mcp only", []string{"mcp/internal/tools/links.go"}, []string{"go"}},
		{"api and mcp", []string{"api/internal/store/store.go", "mcp/run.go"}, []string{"go", "db"}},
		{"docs and console", []string{"README.md", "console/src/routes/+page.svelte"}, []string{"console"}},
		{"problems.go", []string{"api/internal/api/problems.go"}, all},
		{"workflow", []string{".github/workflows/release.yml"}, all},
		{"the map", []string{MapFile}, all},
		{"no group", []string{"newdir/file.txt"}, all},
		{"no group with docs", []string{"README.md", "newdir/file.txt"}, all},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := m.Decide(c.files); !slices.Equal(got, c.want) {
				t.Errorf("Decide(%v) = %v, want %v", c.files, got, c.want)
			}
		})
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		glob, path string
		want       bool
	}{
		{"*.md", "README.md", true},
		{"*.md", "docs/a.md", false},
		{"docs/**", "docs/a.md", true},
		{"docs/**", "docs/images/a.png", true},
		{"docs/**", "docsx/a.md", false},
		{"**/.gitignore", ".gitignore", true},
		{"**/.gitignore", "api/.gitignore", true},
		{"api/*.go", "api/internal/x.go", false},
	}
	for _, c := range cases {
		if got := Match(c.glob, c.path); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.glob, c.path, got, c.want)
		}
	}
}

func TestLoadMapRefusesUnknownCheck(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "m.json")
	if err := os.WriteFile(file, []byte(`{"checks":["go"],"groups":[{"name":"x","paths":["a"],"skip":["lint"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMap(file); err == nil {
		t.Fatal("LoadMap accepted a skip of an unknown check")
	}
}
