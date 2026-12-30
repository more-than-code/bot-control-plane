package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// settingsFile is a settings file of the host: KEY=VALUE lines, as the agent
// reads them (bot-agent, host_env_files). No error carries a value.
type settingsFile struct {
	path  string
	info  os.FileInfo
	lines []string
}

// maxSettingsFile is the agent's limit for such a file.
const maxSettingsFile = 64 << 10

var settingKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func readSettingsFile(path string) (*settingsFile, error) {
	name := filepath.Base(path)
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("%s can't be opened", name)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", name)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s can be read by others; make it 0600 first", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSettingsFile+1))
	if err != nil || len(data) > maxSettingsFile || bytes.ContainsAny(data, "\x00\r") {
		return nil, fmt.Errorf("%s is not a settings file", name)
	}
	out := &settingsFile{path: path, info: info, lines: strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")}
	seen := map[string]bool{}
	for i, line := range out.lines {
		key, ok := settingKey(line)
		if ok && !settingKeyRe.MatchString(key) || ok && seen[key] {
			return nil, fmt.Errorf("line %d of %s is not one new KEY=VALUE", i+1, name)
		}
		seen[key] = true
	}
	return out, nil
}

// settingKey is the key of a line. ok is false for a blank line and a comment.
func settingKey(line string) (key string, ok bool) {
	if trim := strings.TrimSpace(line); trim == "" || strings.HasPrefix(trim, "#") {
		return "", false
	}
	key, _, hasValue := strings.Cut(line, "=")
	if !hasValue {
		return "", true
	}
	return key, true
}

func (f *settingsFile) find(key string) int {
	for i, line := range f.lines {
		if k, ok := settingKey(line); ok && k == key {
			return i
		}
	}
	return -1
}

func (f *settingsFile) get(key string) string {
	i := f.find(key)
	if i < 0 {
		return ""
	}
	_, value, _ := strings.Cut(f.lines[i], "=")
	return value
}

func (f *settingsFile) set(key, value string) {
	if i := f.find(key); i >= 0 {
		f.lines[i] = key + "=" + value
		return
	}
	f.lines = append(f.lines, key+"="+value)
}

// remove takes key out and reports whether it was there.
func (f *settingsFile) remove(key string) bool {
	i := f.find(key)
	if i >= 0 {
		f.lines = append(f.lines[:i:i], f.lines[i+1:]...)
	}
	return i >= 0
}

// write replaces the file in one step, with the same owner and rights. It refuses
// when somebody changed the file since it was read.
func (f *settingsFile) write() error {
	name := filepath.Base(f.path)
	data := []byte(strings.Join(f.lines, "\n") + "\n")
	if len(data) > maxSettingsFile {
		return fmt.Errorf("%s would be too long", name)
	}
	failed := fmt.Errorf("%s can't be written; it is as it was", name)
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".settings-*")
	if err != nil {
		return failed
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	st, ok := f.info.Sys().(*syscall.Stat_t)
	if !ok {
		return failed
	}
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Chown(int(st.Uid), int(st.Gid)), tmp.Chmod(f.info.Mode().Perm()), tmp.Sync()); err != nil {
		return failed
	}
	now, err := os.Lstat(f.path)
	if err != nil || !os.SameFile(now, f.info) || !now.ModTime().Equal(f.info.ModTime()) || now.Size() != f.info.Size() {
		return fmt.Errorf("%s changed in the meantime; run this again", name)
	}
	if err := os.Rename(tmp.Name(), f.path); err != nil {
		return failed
	}
	if dir, err := os.Open(filepath.Dir(f.path)); err == nil {
		_ = dir.Sync()
		dir.Close()
	}
	return nil
}
