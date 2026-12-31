package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/syslog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// The program on the server that runs Deploybot itself
// (docs/spec-ssh-own-server.md). The relay's login there can start this and
// nothing else. It trusts neither the relay nor Deploybot: it checks the
// passkey's answer against its own file and runs the approved command once.

const (
	ownFilePath = "/etc/deploybot-own-server/own-server.json"
	ownStateDir = "/var/lib/deploybot-own-server"
	// maxApproval bounds what is read from the relay, and approvalWait how long.
	maxApproval  = 64 << 10
	approvalWait = 30 * time.Second
	// maxSettings bounds one settings file: a guard of memory.
	maxSettings = 1 << 20
	// clientWait is how long systemd-run may take to end after its unit was told
	// to: the unit has stopWait seconds, then the host kills it.
	clientWait = 5 * time.Second
)

// ownFile is what the server knows. A person puts it there as root.
type ownFile struct {
	HostID   uuid.UUID `json:"host_id"`
	RPID     string    `json:"rp_id"`
	Origin   string    `json:"origin"`
	Passkeys []Passkey `json:"passkeys"`
	// SettingsFiles are the files whose values never leave the server.
	SettingsFiles []string `json:"settings_files"`
}

func parseOwnFile(data []byte) (*ownFile, error) {
	f := &ownFile{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(f); err != nil {
		return nil, fmt.Errorf("not the own server's file: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("not the own server's file: more than one value")
	}
	if err := secureOrigin("origin", f.Origin); err != nil {
		return nil, err
	}
	u, _ := url.Parse(f.Origin)
	switch {
	case f.HostID == uuid.Nil:
		return nil, errors.New("host_id is missing")
	case u.Hostname() != f.RPID:
		return nil, errors.New("rp_id must be the host of origin")
	case len(f.Passkeys) == 0:
		return nil, errors.New("passkeys is empty")
	case len(f.SettingsFiles) == 0:
		return nil, errors.New("settings_files is empty")
	}
	for i := range f.Passkeys {
		if err := f.Passkeys[i].read(); err != nil {
			return nil, fmt.Errorf("passkey %d: %w", i+1, err)
		}
	}
	for _, path := range f.SettingsFiles {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return nil, fmt.Errorf("settings_files: %q is not a full path", path)
		}
	}
	return f, nil
}

// refusal is why nothing was run: what the relay is told, and the cause,
// which goes to the program's error output and so to the relay too. It names no
// value of a file.
type refusal struct {
	reason string
	cause  error
}

func (r *refusal) Error() string { return r.reason + ": " + r.cause.Error() }

// ownServer is one run of the program. The tests change its fields.
type ownServer struct {
	file, state string
	now         func() time.Time
	protection  []string // files and folders, patterns allowed
	run         func(ctx context.Context, terms wire.Command, stdout, stderr io.Writer) (wire.Result, error)
	journal     func(line string) // the server's own log
}

func newOwnServer() *ownServer {
	return &ownServer{file: ownFilePath, state: ownStateDir, now: time.Now, protection: protectionFiles, run: runOwnCommand, journal: toJournal}
}

// toJournal writes to the server's own log, so that what was asked and run here
// can be read without the relay. A log that is down stops nothing.
func toJournal(line string) {
	w, err := syslog.New(syslog.LOG_AUTHPRIV|syslog.LOG_NOTICE, "deploybot-relay")
	if err != nil {
		return
	}
	defer w.Close()
	_ = w.Notice(strings.Map(func(c rune) rune { // one line, whatever a cause quotes
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, line))
}

// RunApproved is `deploybot-relay run-approved`: it reads one approval from
// stdin, checks it and runs its command. It stops the command when stdin
// ends, because then the connection is gone. It returns the exit code.
func RunApproved(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) int {
	return newOwnServer().serve(ctx, stdin, stdout, stderr)
}

// CheckOwnServer is `deploybot-relay check-own-server`: it checks the
// server's file and prints what the person compares with the other pages.
func CheckOwnServer(stdout, stderr io.Writer) int {
	return newOwnServer().check(stdout, stderr)
}

func (o *ownServer) check(stdout, stderr io.Writer) int {
	f, err := o.load()
	var files []settings
	if err == nil {
		files, err = f.settings()
	}
	if err != nil {
		fmt.Fprintln(stderr, "deploybot-relay:", err)
		return 1
	}
	unread := 0
	for i, file := range files {
		for _, note := range file.unread {
			unread++
			fmt.Fprintf(stderr, "deploybot-relay: %s, line %d: %s\n", f.SettingsFiles[i], note.line, note.text)
		}
	}
	if unread > 0 {
		fmt.Fprintln(stderr, "deploybot-relay: a password in these lines might not be hidden. Write each setting as NAME=value on a line of its own.")
		return 1
	}
	fmt.Fprintf(stdout, "host id   %s\napproval  %s\n", f.HostID, f.Origin)
	for _, p := range f.Passkeys {
		fmt.Fprintf(stdout, "passkey   %s\n", p.Fingerprint())
	}
	for _, path := range f.SettingsFiles {
		fmt.Fprintf(stdout, "hidden    the values in %s\n", path)
	}
	for i, file := range files {
		for _, note := range file.short {
			fmt.Fprintf(stdout, "NOT hidden: %s in %s, line %d, has fewer than %d characters\n", note.name, f.SettingsFiles[i], note.line, minHidden)
		}
	}
	return 0
}

func (o *ownServer) serve(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	say := func(a wire.HostAnswer) error { return json.NewEncoder(stdout).Encode(a) }
	// log goes to the relay and to this server's own journal.
	log := func(line string) {
		fmt.Fprintln(stderr, "deploybot-relay:", line)
		o.journal(line)
	}
	request := "a request" // its id, once the passkey is checked
	refuse := func(no *refusal) int {
		log(fmt.Sprintf("%s refused: %s", request, no))
		_ = say(wire.HostAnswer{Refused: no.reason})
		return 1
	}
	in := bufio.NewReaderSize(stdin, maxApproval)
	line := make(chan []byte, 1)
	go func() {
		text, err := in.ReadSlice('\n')
		if err != nil {
			text = nil
		}
		line <- bytes.Clone(text)
		// Nothing more is expected. The end of stdin is the end of the
		// connection.
		_, _ = io.Copy(io.Discard, in)
		cancel()
	}()
	var open wire.Open
	select {
	case text := <-line:
		if err := json.Unmarshal(text, &open); err != nil {
			return refuse(&refusal{wire.ReasonRefused, errors.New("no approval came")})
		}
	case <-time.After(approvalWait):
		return refuse(&refusal{wire.ReasonRefused, errors.New("no approval came in time")})
	}

	// One at a time, for as long as this program runs.
	lock, err := os.OpenFile(filepath.Join(o.state, "lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return refuse(&refusal{wire.ReasonHostFile, err})
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return refuse(&refusal{wire.ReasonBusy, err})
	}
	file, err := o.load()
	if err != nil {
		return refuse(&refusal{wire.ReasonHostFile, err})
	}
	terms, passkey, no := file.approve(open, o.now())
	if no != nil {
		return refuse(no)
	}
	request = "request " + terms.Request.String()
	values, err := file.values()
	if err != nil {
		return refuse(&refusal{wire.ReasonHostFile, err})
	}
	before := o.snapshot()
	if no := o.spend(terms.Request); no != nil {
		return refuse(no)
	}
	log(fmt.Sprintf("%s approved by passkey %s", request, passkey))
	if err := say(wire.HostAnswer{Started: true}); err != nil {
		return 1 // the connection is gone, so nobody waits for it
	}

	var kept [2]wire.Writer
	stdoutHidden, stderrHidden := newHider(&kept[0], values), newHider(&kept[1], values)
	result, err := o.run(ctx, terms, stdoutHidden, stderrHidden)
	if err != nil {
		return refuse(&refusal{wire.ReasonNoStart, err})
	}
	if err := errors.Join(stdoutHidden.Close(), stderrHidden.Close()); err != nil {
		return 1
	}
	result.Number, result.Stdout, result.Stderr = 1, kept[0].Output(), kept[1].Output()
	names := changed(before, o.snapshot())
	log(fmt.Sprintf("%s %s, %d protected files changed", request, ending(result), len(names)))
	// The command itself may have put new values into a settings file.
	if now, err := file.values(); err == nil {
		values = append(values, now...)
		for _, part := range []*[]byte{&result.Stdout.Head, &result.Stdout.Tail, &result.Stderr.Head, &result.Stderr.Tail} {
			*part = hide(*part, now)
		}
	}
	for i, name := range names { // the command chose them
		names[i] = string(hide([]byte(name), values))
	}
	if err := say(wire.HostAnswer{Result: &result, Changed: names}); err != nil {
		return 1
	}
	return 0
}

// ending is how a command ended, for the log.
func ending(result wire.Result) string {
	if result.Exit != nil {
		return fmt.Sprintf("ended with exit code %d", *result.Exit)
	}
	return fmt.Sprintf("was stopped (%s)", result.Stopped)
}

// load reads the server's file, which only root may be able to write.
func (o *ownServer) load() (*ownFile, error) {
	f, err := os.Open(o.file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); !ok || int(owner.Uid) != os.Geteuid() || info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s can be written by others", o.file)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFile {
		return nil, fmt.Errorf("%s is too long", o.file)
	}
	return parseOwnFile(data)
}

// approve checks the approval. It returns the terms and the fingerprint of the
// passkey.
func (f *ownFile) approve(open wire.Open, now time.Time) (wire.Command, string, *refusal) {
	text := []byte(open.Terms)
	terms, err := wire.ParseCommand(text)
	if err != nil {
		return terms, "", &refusal{wire.ReasonRefused, err}
	}
	if err = terms.CanStart(now); terms.HostID != f.HostID {
		err = errors.New("the terms are for another host")
	}
	if err != nil {
		return terms, "", &refusal{wire.ReasonRefused, err}
	}
	key, err := (&File{RPID: f.RPID, Origin: f.Origin, Passkeys: f.Passkeys}).verify(wire.ChallengeCommand(text), open.Answer)
	if err != nil {
		return terms, "", &refusal{wire.ReasonRefused, err}
	}
	return terms, key.Fingerprint(), nil
}

// values is what must be hidden.
func (f *ownFile) values() ([]string, error) {
	files, err := f.settings()
	var out []string
	for _, file := range files {
		out = append(out, file.values...)
	}
	return out, err
}

// settings reads the settings files. One that cannot be read is an error:
// without it a password could leave the server.
func (f *ownFile) settings() ([]settings, error) {
	var out []settings
	for _, path := range f.SettingsFiles {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(file, maxSettings+1))
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		if len(data) > maxSettings {
			return nil, fmt.Errorf("%s is too long", path)
		}
		out = append(out, readSettings(string(data)))
	}
	return out, nil
}

// spend writes down that the request is used, before its command starts: a
// power cut can lose a run and never repeats one.
func (o *ownServer) spend(request uuid.UUID) *refusal {
	dir := filepath.Join(o.state, "used")
	f, err := os.OpenFile(filepath.Join(dir, request.String()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return &refusal{wire.ReasonUsed, errors.New("this request was run before")}
	}
	if err == nil {
		err = errors.Join(f.Sync(), f.Close())
	}
	if err == nil {
		var folder *os.File
		if folder, err = os.Open(dir); err == nil {
			err = errors.Join(folder.Sync(), folder.Close())
		}
	}
	if err != nil {
		return &refusal{wire.ReasonNotSaved, err}
	}
	return nil
}

// ownUnit is the arguments of systemd-run for a unit of this program.
func ownUnit(unit string, limit time.Duration, more ...string) []string {
	return append([]string{"--quiet", "--pipe", "--wait", "--collect", "--unit=" + unit, "--description=Approved command (deploybot-relay)",
		"-p", "TimeoutStopSec=" + stopWait, "-p", "RuntimeMaxSec=" + strconv.Itoa(int(limit/time.Second))}, more...)
}

// commandProperties are the arguments that only the command's unit has.
func commandProperties(terms wire.Command, guard string) []string {
	out := []string{"--setenv=HOME=/root", "-p", "BindsTo=" + guard + ".service", "-p", "After=" + guard + ".service"}
	if !terms.Internet {
		// A guard against accidents: root can have another service connect.
		out = append(out, "-p", "IPAddressDeny=any", "-p", "IPAddressAllow=127.0.0.1", "-p", "IPAddressAllow=::1")
	}
	// systemd fills in $NAME in a command line itself, so each $ is doubled.
	return append(out, "--", "/bin/sh", "-c", strings.ReplaceAll(terms.Command, "$", "$$"))
}

// runOwnCommand runs the command as root in a unit of its own, bound to a
// guard: a unit that ends as soon as this program is gone, however it went.
// When it returns, everything in the command's unit has ended. An error means
// that the command never started.
func runOwnCommand(ctx context.Context, terms wire.Command, stdout, stderr io.Writer) (wire.Result, error) {
	const program = "/usr/bin/systemd-run"
	limit := time.Duration(terms.Seconds) * time.Second
	name := "deploybot-relay-" + terms.Request.String()
	guard := exec.Command(program, append(ownUnit(name, limit+commandGrace), "--", "/bin/cat")...)
	in, err := guard.StdinPipe()
	if err != nil {
		return wire.Result{}, err
	}
	out, err := guard.StdoutPipe()
	if err != nil {
		return wire.Result{}, err
	}
	if err := guard.Start(); err != nil {
		return wire.Result{}, err
	}
	release := func() { _ = in.Close(); _ = guard.Wait() }
	defer release()
	if _, err := io.WriteString(in, guardReady+"\n"); err != nil {
		return wire.Result{}, err
	}
	if line, err := bufio.NewReader(io.LimitReader(out, 1024)).ReadString('\n'); err != nil || strings.TrimSpace(line) != guardReady {
		return wire.Result{}, errors.New("the guard did not start")
	}

	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, limit+commandGrace)
	defer cancel()
	command := exec.CommandContext(ctx, program, append(ownUnit(name+"-1", limit), commandProperties(terms, name)...)...)
	command.Stdout, command.Stderr = stdout, stderr
	// Ending the guard ends the command's unit, and systemd-run with it.
	command.Cancel = in.Close
	// Something that left the unit may hold the output open.
	command.WaitDelay = clientWait
	if err := command.Start(); err != nil {
		return wire.Result{}, err
	}
	err = command.Wait()
	var exit *exec.ExitError
	code := 0
	switch {
	case err == nil || errors.Is(err, exec.ErrWaitDelay) && command.ProcessState.Success():
	case ctx.Err() != nil:
		stopped := wire.StoppedSession
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			stopped = wire.StoppedTime
		}
		return wire.Result{Stopped: stopped}, nil
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		code = exit.ExitCode()
	default:
		return wire.Result{Stopped: wire.StoppedSession}, nil
	}
	if code != 0 && time.Since(started) >= limit {
		return wire.Result{Stopped: wire.StoppedTime}, nil
	}
	return wire.Result{Exit: &code}, nil
}

// protectionFiles is what keeps this server closed: this program and its
// settings, the SSH server, sudo, how logins are checked, users and their SSH
// keys, what every program or shell of root loads, systemd units, Docker's
// settings and cron. A folder counts with everything in it.
var protectionFiles = []string{
	"/usr/local/lib/deploybot-own-server", "/etc/deploybot-own-server",
	"/etc/ssh", "/usr/sbin/sshd", "/usr/lib/openssh",
	"/etc/sudoers", "/etc/sudoers.d", "/etc/sudo.conf", "/usr/bin/sudo",
	"/etc/pam.d", "/etc/ld.so.preload", "/etc/ld.so.conf", "/etc/ld.so.conf.d",
	"/etc/environment", "/etc/profile", "/etc/profile.d", "/root/.profile", "/root/.bashrc", "/root/.bash_profile", "/root/.bash_login",
	"/etc/passwd", "/etc/shadow", "/etc/group", "/etc/gshadow",
	"/root/.ssh", "/home/*/.ssh",
	"/etc/systemd", "/usr/local/lib/systemd", "/usr/lib/systemd/system", "/run/systemd/system", "/usr/bin/systemd-run",
	"/etc/docker/daemon.json",
	"/etc/crontab", "/etc/cron.*", "/var/spool/cron",
}

// maxMarked bounds a file that is read whole for its mark, a guard of memory:
// of a longer one the size and the time count.
const maxMarked = 64 << 20

// maxChanged bounds the names in an answer.
const maxChanged = 50

// maxChangedName bounds one of them, so that the answer always fits a message.
const maxChangedName = 300

// snapshot returns a short mark for every file on the list.
func (o *ownServer) snapshot() map[string]string {
	out := map[string]string{}
	for _, pattern := range o.protection {
		roots, _ := filepath.Glob(pattern)
		for _, root := range roots {
			// What a link of root leads to counts too: WalkDir does not follow
			// it. Of another user's link only the link itself counts.
			if to, err := filepath.EvalSymlinks(root); err == nil && to != root && isOwn(root) {
				out[root] = fileMark(root)
				root = to
			}
			_ = filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
				out[path] = fileMark(path)
				if err != nil {
					out[path] += " " + err.Error()
				}
				return nil
			})
		}
	}
	return out
}

// isOwn says that path itself, not what it leads to, belongs to root, as whom
// this program runs.
func isOwn(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(owner.Uid) == os.Geteuid()
}

func fileMark(path string) string {
	info, err := os.Lstat(path)
	if err != nil {
		return err.Error()
	}
	mark := info.Mode().String()
	if owner, ok := info.Sys().(*syscall.Stat_t); ok {
		mark += fmt.Sprintf(" %d:%d", owner.Uid, owner.Gid)
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		to, _ := os.Readlink(path)
		return mark + " " + to
	case info.Mode().IsRegular() && info.Size() > maxMarked:
		return fmt.Sprintf("%s %d %s", mark, info.Size(), info.ModTime())
	case info.Mode().IsRegular():
		data, err := os.ReadFile(path)
		if err != nil {
			return mark + " " + err.Error()
		}
		return mark + " " + fingerprint(data)
	}
	return mark
}

// changed names the files that differ, in order. A name that cannot be read as
// it is comes quoted, and a long one is cut.
func changed(before, after map[string]string) []string {
	var out []string
	for path, mark := range before {
		if after[path] != mark {
			out = append(out, path)
		}
	}
	for path := range after {
		if _, was := before[path]; !was {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	if more := len(out) - maxChanged; more > 0 {
		out = append(out[:maxChanged], fmt.Sprintf("and %d more", more))
	}
	for i, path := range out {
		if !wire.Readable(path, maxChangedName) {
			out[i] = strconv.QuoteToASCII(path)
			if len(out[i]) > maxChangedName {
				out[i] = out[i][:maxChangedName] + "..."
			}
		}
	}
	return out
}
