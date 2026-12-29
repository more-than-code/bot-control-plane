package volumecopy

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// The kinds of item that a copy holds.
const (
	kindFile = "file"
	kindDir  = "dir"
	kindLink = "link" // a symbolic link
	kindHard = "hard" // another name of a file that came before
)

const (
	// maxHeader is the largest item description, attributes included. Linux
	// keeps at most 64 KiB in one attribute and at most 4 KiB in a path. It
	// guards the memory of both sides.
	maxHeader = 1 << 20
	maxPath   = 4096 // PATH_MAX
	modeBits  = 0o7777
	blockSize = 4096 // the usual size of a disk block, to estimate the space
)

// item describes one name in a volume. Its JSON form is both what is sent and
// what the comparison covers, so what is not kept is not in it. Paths and
// link targets are bytes: Linux file names need not be UTF-8.
type item struct {
	Path  []byte `json:"p"` // below the volume; "." is its top folder
	Kind  string `json:"k"`
	Mode  uint32 `json:"m,omitempty"` // permission bits with setuid, setgid and sticky
	UID   uint32 `json:"u,omitempty"`
	GID   uint32 `json:"g,omitempty"`
	Size  int64  `json:"s,omitempty"` // of a file
	MTime int64  `json:"t,omitempty"` // in nanoseconds
	Link  []byte `json:"l,omitempty"` // a link's target, or the file that a hard link names
	Attrs []attr `json:"x,omitempty"`
}

type attr struct {
	Name  []byte `json:"n"`
	Value []byte `json:"v"`
}

// space estimates what the item takes on the disk: a block for itself, its
// content in whole blocks, and its link target and attributes. The old side
// adds this up to say what it needs, the new side to hold it to that.
func (it item) space() int64 {
	n := blockSize + (it.Size+blockSize-1)/blockSize*blockSize + int64(len(it.Link))
	for _, a := range it.Attrs {
		n += int64(len(a.Name) + len(a.Value))
	}
	return n
}

// inode names a file apart from its paths.
type inode struct{ dev, ino uint64 }

func inodeOf(fi fs.FileInfo) inode {
	st := statOf(fi)
	return inode{uint64(st.Dev), st.Ino}
}

func statOf(fi fs.FileInfo) *syscall.Stat_t { return fi.Sys().(*syscall.Stat_t) }

// walker lists a volume in one fixed order: a folder, then what is in it by
// name. Two equal volumes give the same list.
type walker struct {
	root *os.Root
	// skip is a name at the top that is left out: the marker of the new volume.
	skip string
	max  int64
	// changing lets a name vanish between the listing and the look at it.
	changing bool

	counts Counts
	seen   map[inode]string // the first path of each file that has several
}

// entry is one name as the walk found it.
type entry struct {
	path string
	fi   fs.FileInfo
}

func (w *walker) walk(visit func(entry) error) error {
	w.counts, w.seen = Counts{}, map[inode]string{}
	fi, err := w.root.Lstat(".")
	if err != nil {
		return fail(ReasonRead, err)
	}
	w.counts.Items++
	if err := visit(entry{".", fi}); err != nil {
		return err
	}
	return w.dir(".", visit)
}

func (w *walker) dir(dir string, visit func(entry) error) error {
	names, err := w.names(dir)
	if err != nil {
		return err
	}
	for _, name := range names {
		if dir == "." && name == w.skip {
			continue
		}
		p := path.Join(dir, name)
		fi, err := w.root.Lstat(p)
		if w.gone(err) {
			w.counts.Changed++
			continue
		}
		if err != nil {
			return fail(ReasonRead, err)
		}
		switch fi.Mode().Type() {
		case fs.ModeSocket, fs.ModeNamedPipe:
			w.counts.Skipped++
			continue
		case fs.ModeDevice, fs.ModeDevice | fs.ModeCharDevice:
			return fail(ReasonDevice, nil)
		case 0, fs.ModeDir, fs.ModeSymlink:
		default:
			return fail(ReasonRead, nil)
		}
		if w.counts.Items++; w.counts.Items > w.max {
			return fail(ReasonItems, nil)
		}
		if err := visit(entry{p, fi}); err != nil {
			return err
		}
		if fi.IsDir() {
			if err := w.dir(p, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *walker) names(dir string) ([]string, error) {
	// O_DIRECTORY: something else may have this name by now, and opening a
	// pipe would wait.
	f, err := w.root.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if w.gone(err) || w.changing && (errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP)) {
		w.counts.Changed++
		return nil, nil
	}
	if err != nil {
		return nil, fail(ReasonRead, err)
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil && !w.gone(err) {
		return nil, fail(ReasonRead, err)
	}
	slices.Sort(names)
	return names, nil
}

func (w *walker) gone(err error) bool { return w.changing && errors.Is(err, fs.ErrNotExist) }

// first is the path under which the walk met this file before, or "".
func (w *walker) first(p string, fi fs.FileInfo) string {
	st := statOf(fi)
	if !fi.Mode().IsRegular() || st.Nlink < 2 {
		return ""
	}
	id := inodeOf(fi)
	if before, ok := w.seen[id]; ok {
		return before
	}
	w.seen[id] = p
	return ""
}

// errVanished is an item that is gone or something else since the walk saw it.
var errVanished = errors.New("the item is not what it was")

// opened is an item with its open file, which is nil for links.
type opened struct {
	item item
	f    *os.File
	fi   fs.FileInfo
}

// open describes the entry from the open file, not from its name: the volume
// may be in use, and the name may lead to something else by now. In that case
// it returns errVanished.
func (w *walker) open(e entry) (_ opened, err error) {
	defer func() {
		// A later name of the file must not lead to one that was never sent.
		if errors.Is(err, errVanished) {
			delete(w.seen, inodeOf(e.fi))
		}
	}()
	it := item{Path: []byte(e.path)}
	if first := w.first(e.path, e.fi); first != "" {
		it.Kind, it.Link = kindHard, []byte(first)
		return opened{item: it, fi: e.fi}, nil
	}
	if e.fi.Mode().Type() == fs.ModeSymlink {
		target, err := w.root.Readlink(e.path)
		if err != nil {
			return opened{}, errVanished
		}
		st := statOf(e.fi)
		it.Kind, it.Link, it.UID, it.GID = kindLink, []byte(target), st.Uid, st.Gid
		return opened{item: it, fi: e.fi}, nil
	}
	f, err := w.root.OpenFile(e.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENXIO) {
		return opened{}, errVanished
	}
	if err != nil {
		return opened{}, fail(ReasonRead, err)
	}
	fi, err := f.Stat()
	if err != nil || !os.SameFile(fi, e.fi) || fi.Mode().Type() != e.fi.Mode().Type() {
		f.Close()
		return opened{}, errVanished
	}
	st := statOf(fi)
	it.Mode, it.UID, it.GID, it.MTime = st.Mode&modeBits, st.Uid, st.Gid, fi.ModTime().UnixNano()
	it.Kind = kindDir
	if fi.Mode().IsRegular() {
		it.Kind, it.Size = kindFile, fi.Size()
	}
	var left int64
	if it.Attrs, left, err = readAttrs(f); err != nil {
		f.Close()
		return opened{}, err
	}
	w.counts.NotKept += left
	return opened{it, f, fi}, nil
}

// keptAttr reports whether a copy keeps an extended attribute: those that the
// app or its admin set, and access lists.
func keptAttr(name string) bool {
	return strings.HasPrefix(name, "user.") || name == "system.posix_acl_access" || name == "system.posix_acl_default"
}

// readAttrs returns the attributes to keep, by name, and how many others
// there are. SELinux labels are neither: each host gives its own.
func readAttrs(f *os.File) (kept []attr, others int64, err error) {
	fd := int(f.Fd())
	names, err := attrNames(fd)
	if err != nil {
		return nil, 0, fail(ReasonRead, err)
	}
	total := 0
	for _, name := range names {
		if name == "security.selinux" {
			continue
		}
		if !keptAttr(name) {
			others++
			continue
		}
		value, err := grow(func(b []byte) (int, error) { return unix.Fgetxattr(fd, name, b) })
		if errors.Is(err, unix.ENODATA) {
			continue // removed since the listing
		}
		if err != nil {
			return nil, 0, fail(ReasonRead, err)
		}
		// Sent as base64, so a third longer; the path needs room as well.
		if total += len(name) + len(value); total > maxHeader/2 {
			return nil, 0, fail(ReasonAttributes, nil)
		}
		kept = append(kept, attr{[]byte(name), value})
	}
	return kept, others, nil
}

func attrNames(fd int) ([]string, error) {
	list, err := grow(func(b []byte) (int, error) { return unix.Flistxattr(fd, b) })
	if errors.Is(err, unix.ENOTSUP) || len(list) == 0 && err == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := strings.Split(strings.TrimSuffix(string(list), "\x00"), "\x00")
	slices.Sort(names)
	return names, nil
}

// grow calls read with a buffer that is large enough, also when the value
// grows between the two calls.
func grow(read func([]byte) (int, error)) ([]byte, error) {
	for {
		n, err := read(nil)
		if err != nil || n == 0 {
			return nil, err
		}
		b := make([]byte, n)
		if n, err = read(b); errors.Is(err, unix.ERANGE) {
			continue
		}
		return b[:max(n, 0)], err
	}
}

// digest is the running sum over a list of items and the files' contents.
type digest struct{ h hash.Hash }

func newDigest() digest { return digest{sha256.New()} }

// add covers the item's description and, of a file, its content's sum.
func (d digest) add(header, content []byte) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(header)))
	d.h.Write(n[:])
	d.h.Write(header)
	d.h.Write(content)
}

func (d digest) sum() []byte { return d.h.Sum(nil) }

func (it item) encode() ([]byte, error) {
	b, err := json.Marshal(it)
	if err == nil && len(b) > maxHeader {
		err = fail(ReasonAttributes, nil)
	}
	return b, err
}

// looks remembers how each item of the old volume looked when it was sent, so
// that a second look finds what changed since. It holds two short sums for
// each item, not its name.
type looks struct {
	list []look
}

type look struct{ path, state uint64 }

func lookAt(p string, fi fs.FileInfo) look {
	st := statOf(fi)
	size := fi.Size()
	if fi.IsDir() {
		size = 0
	}
	state := sha256.New()
	for _, n := range []uint64{uint64(st.Mode), st.Ino, uint64(size),
		uint64(st.Mtim.Sec), uint64(st.Mtim.Nsec), uint64(st.Ctim.Sec), uint64(st.Ctim.Nsec)} {
		_ = binary.Write(state, binary.BigEndian, n)
	}
	of := func(b []byte) uint64 { return binary.BigEndian.Uint64(b) }
	name := sha256.Sum256([]byte(p))
	return look{of(name[:]), of(state.Sum(nil))}
}

func (l *looks) add(p string, fi fs.FileInfo) { l.list = append(l.list, lookAt(p, fi)) }

// changed walks the volume again and counts the items that are new, gone or
// different.
func (l *looks) changed(w *walker) (int64, error) {
	byPath := func(a, b look) int { return cmp.Compare(a.path, b.path) }
	slices.SortFunc(l.list, byPath)
	var same, now int64
	err := w.walk(func(e entry) error {
		now++
		k := lookAt(e.path, e.fi)
		if i, ok := slices.BinarySearchFunc(l.list, k, byPath); ok && l.list[i].state == k.state {
			same++
		}
		return nil
	})
	// Every item that is not the same counts once: a changed one is in both
	// lists.
	return max(int64(len(l.list)), now) - same, err
}

// copyBuffer is large enough to keep the disk and the network busy.
const copyBuffer = 256 << 10

// readFile copies exactly size bytes of f, which may shrink or grow
// meanwhile. short is true when bytes were missing; zeros take their place.
func readFile(dst io.Writer, f io.Reader, size int64, buf []byte) (short bool, err error) {
	n, err := io.CopyBuffer(writerOnly{dst}, readerOnly{io.LimitReader(f, size)}, buf)
	if err != nil {
		return false, err
	}
	if n == size {
		return false, nil
	}
	clear(buf)
	for left := size - n; left > 0; {
		k := min(left, int64(len(buf)))
		if _, err := dst.Write(buf[:k]); err != nil {
			return true, err
		}
		left -= k
	}
	return true, nil
}

// These hide ReadFrom and WriteTo, so that io.CopyBuffer uses the buffer.
type (
	writerOnly struct{ io.Writer }
	readerOnly struct{ io.Reader }
)
