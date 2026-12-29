package volumecopy

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// target is the new volume.
type target struct {
	root       *os.Root
	id         string // the copy's, which the marker holds
	max        int64
	reservePct int64
	// limit is how much space the old side's items may take (item.space): what
	// the check found room for.
	limit int64
}

// check refuses a volume that is not empty or too small for s.
func (t *target) check(s survey) error {
	f, err := t.root.Open(".")
	if err != nil {
		return fail(ReasonRead, err)
	}
	defer f.Close()
	if names, err := f.Readdirnames(1); len(names) > 0 {
		return fail(ReasonNotEmpty, nil)
	} else if err != io.EOF {
		return fail(ReasonRead, err)
	}
	if s.Items < 0 || s.Need < 0 || s.Need > 1<<60 {
		return fail(ReasonPeer, nil)
	}
	if s.Items > t.max {
		return fail(ReasonItems, nil)
	}
	var disk unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &disk); err != nil {
		return fail(ReasonRead, err)
	}
	t.limit = s.Need + s.Need/100*t.reservePct
	if free := int64(disk.Bavail) * disk.Bsize; free < t.limit {
		return fail(ReasonSpace, nil)
	}
	// Some file systems count no inodes and say 0.
	if disk.Files > 0 && int64(disk.Ffree) < s.Items {
		return fail(ReasonSpace, nil)
	}
	return nil
}

// mark writes the marker, before anything else. The check was a while ago, so
// it looks again if the volume is empty. The marker gets this copy's id only
// after that: until then, no cleanup takes what is there for this copy's.
func (t *target) mark() error {
	f, err := t.root.OpenFile(MarkerName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return fail(ReasonNotEmpty, err)
	}
	if err != nil {
		return writeFailure(err)
	}
	if err := t.alone(); err != nil {
		f.Close()
		_ = t.root.Remove(MarkerName) // without an id it allows nothing, so it may stay
		return err
	}
	_, err = f.WriteString(t.id)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return writeFailure(err)
	}
	return t.sync()
}

// alone refuses a volume that holds anything but the marker.
func (t *target) alone() error {
	f, err := t.root.Open(".")
	if err != nil {
		return fail(ReasonRead, err)
	}
	defer f.Close()
	names, err := f.Readdirnames(2)
	if err != nil && err != io.EOF {
		return fail(ReasonRead, err)
	}
	if len(names) != 1 || names[0] != MarkerName {
		return fail(ReasonNotEmpty, nil)
	}
	return nil
}

func (t *target) sync() error {
	f, err := t.root.Open(".")
	if err != nil {
		return writeFailure(err)
	}
	defer f.Close()
	if err := unix.Syncfs(int(f.Fd())); err != nil {
		return writeFailure(err)
	}
	return nil
}

func writeFailure(err error) error {
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return fail(ReasonSpace, err)
	case errors.Is(err, syscall.ENOTSUP):
		return fail(ReasonUnsupported, err)
	}
	return fail(ReasonWrite, err)
}

// receive writes what the old side sends and returns the old side's sum. It
// trusts nothing about it: every item must be new, in a folder that this copy
// just made and that is still being filled, so no path leads through a link.
func (t *target) receive(src io.Reader, p *progress) ([]byte, error) {
	in := bufio.NewReaderSize(src, copyBuffer)
	buf := make([]byte, copyBuffer)
	var frame []byte
	var open []item // the folders from the top to the one being filled
	var items int64
	left := t.limit
	for {
		kind, body, err := readFrame(in, &frame)
		if err != nil {
			return nil, err
		}
		if kind == frameEnd {
			var e end
			if json.Unmarshal(body, &e) != nil || len(open) == 0 {
				return nil, fail(ReasonPeer, nil)
			}
			return e.Digest, t.finishDirs(&open, 0)
		}
		var it item
		if kind != frameItem || json.Unmarshal(body, &it) != nil || !it.valid() || (string(it.Path) == ".") != (items == 0) {
			return nil, fail(ReasonPeer, nil)
		}
		if items++; items > t.max {
			return nil, fail(ReasonItems, nil)
		}
		if items > 1 {
			// Folders are finished once nothing more comes for them.
			dir := path.Dir(string(it.Path))
			n := len(open)
			for n > 0 && string(open[n-1].Path) != dir {
				n--
			}
			if n == 0 {
				return nil, fail(ReasonPeer, nil)
			}
			if err := t.finishDirs(&open, n); err != nil {
				return nil, err
			}
		}
		// The size by itself first: space would overflow with a huge one.
		if it.Size > left || it.space() > left {
			return nil, fail(ReasonSpace, nil)
		}
		left -= it.space()
		if err := t.put(it, in, buf); err != nil {
			return nil, err
		}
		if it.Kind == kindDir {
			open = append(open, it)
		}
		p.add(it)
	}
}

// valid checks an item by itself.
func (it item) valid() bool {
	p := string(it.Path)
	if p == "." {
		return it.Kind == kindDir && it.fits()
	}
	if p == "" || len(p) > maxPath || strings.ContainsRune(p, 0) || p == MarkerName {
		return false
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return it.fits()
}

// fits reports whether the fields belong to the kind.
func (it item) fits() bool {
	for _, a := range it.Attrs {
		if !keptAttr(string(a.Name)) || bytes.IndexByte(a.Name, 0) >= 0 {
			return false
		}
	}
	isLink := it.Kind == kindLink || it.Kind == kindHard
	switch {
	case it.Mode&^modeBits != 0, it.Size < 0, it.Size != 0 && it.Kind != kindFile:
		return false
	case isLink != (len(it.Link) > 0), len(it.Link) > maxPath, bytes.IndexByte(it.Link, 0) >= 0, isLink && len(it.Attrs) > 0:
		return false
	}
	return it.Kind == kindFile || it.Kind == kindDir || isLink
}

func (t *target) put(it item, in io.Reader, buf []byte) error {
	p := string(it.Path)
	switch it.Kind {
	case kindDir:
		if p == "." {
			return nil // the volume itself; finishDirs sets its owner and mode
		}
		if err := t.root.Mkdir(p, 0o700); err != nil {
			return t.newFailure(err)
		}
		return nil
	case kindLink:
		if err := t.root.Symlink(string(it.Link), p); err != nil {
			return t.newFailure(err)
		}
		if err := t.root.Lchown(p, int(it.UID), int(it.GID)); err != nil {
			return writeFailure(err)
		}
		return nil
	case kindHard:
		// Only another name of a file that this copy wrote.
		first := item{Path: it.Link, Kind: kindFile}
		if !first.valid() {
			return fail(ReasonPeer, nil)
		}
		if fi, err := t.root.Lstat(string(it.Link)); err != nil || !fi.Mode().IsRegular() {
			return fail(ReasonPeer, err)
		}
		if err := t.root.Link(string(it.Link), p); err != nil {
			return t.newFailure(err)
		}
		return nil
	}
	f, err := t.root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return t.newFailure(err)
	}
	defer f.Close()
	src := &readErr{r: in}
	n, err := io.CopyBuffer(writerOnly{f}, readerOnly{io.LimitReader(src, it.Size)}, buf)
	switch {
	case src.err != nil, err == nil && n < it.Size:
		return fail(ReasonLost, err)
	case err != nil:
		return writeFailure(err)
	}
	return t.dress(f, it)
}

// newFailure: a name that exists already was sent twice.
func (t *target) newFailure(err error) error {
	if errors.Is(err, fs.ErrExist) {
		return fail(ReasonPeer, err)
	}
	return writeFailure(err)
}

// finishDirs sets the owner, mode and time of the folders after the first n,
// the deepest first: writing into a folder changes its time.
func (t *target) finishDirs(open *[]item, n int) error {
	for i := len(*open) - 1; i >= n; i-- {
		f, err := t.root.OpenFile(string((*open)[i].Path), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return writeFailure(err)
		}
		err = t.dress(f, (*open)[i])
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	*open = (*open)[:n]
	return nil
}

// dress gives an open file or folder what its item says, in this order: a new
// owner clears setuid, an access list sets mode bits, and all of it comes
// before the time.
func (t *target) dress(f *os.File, it item) error {
	fd := int(f.Fd())
	if err := unix.Fchown(fd, int(it.UID), int(it.GID)); err != nil {
		return writeFailure(err)
	}
	for _, a := range it.Attrs {
		if err := unix.Fsetxattr(fd, string(a.Name), a.Value, 0); err != nil {
			return writeFailure(err)
		}
	}
	if err := unix.Fchmod(fd, it.Mode); err != nil {
		return writeFailure(err)
	}
	if err := setTime(fd, it.MTime); err != nil {
		return writeFailure(err)
	}
	return nil
}

// setTime works on the open file, so no name can lead elsewhere.
func setTime(fd int, mtime int64) error {
	when := unix.NsecToTimespec(mtime)
	return unix.UtimesNanoAt(unix.AT_FDCWD, "/proc/self/fd/"+strconv.Itoa(fd), []unix.Timespec{when, when}, 0)
}

// compare flushes everything to the disk, reads it back and compares it with
// the old side's sum.
func (t *target) compare(sent []byte) (Counts, error) {
	if err := t.sync(); err != nil {
		return Counts{}, err
	}
	w := &walker{root: t.root, skip: MarkerName, max: t.max}
	all := newDigest()
	buf := make([]byte, copyBuffer)
	var files, size int64
	err := w.walk(func(e entry) error {
		o, err := w.open(e)
		if errors.Is(err, errVanished) {
			return fail(ReasonDiffers, err)
		}
		if err != nil {
			return err
		}
		if o.f != nil {
			defer o.f.Close()
		}
		header, err := o.item.encode()
		if err != nil {
			return err
		}
		var content []byte
		if o.item.Kind == kindFile {
			files++
			size += o.item.Size
			// From the disk, not from memory. Only advice, so a refusal is no
			// failure.
			_ = unix.Fadvise(int(o.f.Fd()), 0, 0, unix.FADV_DONTNEED)
			h := sha256.New()
			if short, err := readFile(h, o.f, o.item.Size, buf); err != nil || short {
				return fail(ReasonRead, err)
			}
			content = h.Sum(nil)
		}
		all.add(header, content)
		return nil
	})
	if err != nil {
		return Counts{}, err
	}
	if !equalSums(sent, all.sum()) {
		return Counts{}, fail(ReasonDiffers, nil)
	}
	return Counts{Items: w.counts.Items, Files: files, Bytes: size}, nil
}

// marked says whether the volume has this copy's marker. bare is true when it
// holds nothing at all, or only a marker whose content was never written.
func (t *target) marked() (ours, bare bool, err error) {
	f, err := t.root.Open(".")
	if err != nil {
		return false, false, fail(ReasonRead, err)
	}
	names, err := f.Readdirnames(2)
	f.Close()
	if err != nil && err != io.EOF {
		return false, false, fail(ReasonRead, err)
	}
	bare = len(names) == 0
	m, err := t.root.OpenFile(MarkerName, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, bare, nil
	}
	if err != nil {
		return false, false, fail(ReasonRead, err)
	}
	defer m.Close()
	if fi, err := m.Stat(); err != nil || !fi.Mode().IsRegular() {
		return false, false, nil
	}
	got, err := io.ReadAll(io.LimitReader(m, int64(len(t.id))+1))
	if err != nil {
		return false, false, fail(ReasonRead, err)
	}
	return string(got) == t.id, len(names) == 1 && len(got) == 0, nil
}

// finish removes this copy's marker and nothing else. The volume's own time
// stays as it was copied.
func (t *target) finish() error {
	ours, _, err := t.marked()
	if err != nil || !ours {
		return err
	}
	fi, err := t.root.Lstat(".")
	if err != nil {
		return fail(ReasonRead, err)
	}
	if err := t.root.Remove(MarkerName); err != nil {
		return writeFailure(err)
	}
	if err := t.root.Chtimes(".", time.Time{}, fi.ModTime()); err != nil {
		return writeFailure(err)
	}
	return t.sync()
}

// empty removes what this copy wrote, the marker last. A volume without this
// copy's marker is left alone; that is a failure only if it holds something.
func (t *target) empty() error {
	ours, bare, err := t.marked()
	if err != nil {
		return err
	}
	if !ours && !bare {
		return fail(ReasonForeign, nil)
	}
	f, err := t.root.OpenFile(".", os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return fail(ReasonRead, err)
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return fail(ReasonRead, err)
	}
	if len(names) == 0 {
		return nil // nothing was written, the marker included
	}
	for _, name := range names {
		if name == MarkerName {
			continue
		}
		if err := t.root.RemoveAll(name); err != nil {
			return writeFailure(err)
		}
	}
	if err := t.sync(); err != nil {
		return err
	}
	if err := t.resetTop(int(f.Fd())); err != nil {
		return err
	}
	if err := t.root.Remove(MarkerName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return writeFailure(err)
	}
	return t.sync()
}

// resetTop makes the volume's top folder what Docker makes of a new volume.
func (t *target) resetTop(fd int) error {
	names, err := attrNames(fd)
	if err != nil {
		return fail(ReasonRead, err)
	}
	for _, name := range names {
		if keptAttr(name) {
			if err := unix.Fremovexattr(fd, name); err != nil {
				return writeFailure(err)
			}
		}
	}
	if err := errors.Join(unix.Fchown(fd, os.Geteuid(), os.Getegid()), unix.Fchmod(fd, 0o755)); err != nil {
		return writeFailure(err)
	}
	return nil
}
