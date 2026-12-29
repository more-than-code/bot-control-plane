package volumecopy

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"sync/atomic"
)

// The frames that the two sides send each other: a letter, four bytes with
// the length, and JSON. A file's content follows its item without a frame.
const (
	frameSurvey  = 's' // old to new: survey
	frameVerdict = 'v' // new to old: verdict, after the check and after the comparison
	frameGo      = 'g' // new to old: the marker is written, send
	frameItem    = 'i' // old to new: item
	frameEnd     = 'e' // old to new: end
)

// survey is what the old volume needs of the new one.
type survey struct {
	Items int64 `json:"items"`
	Need  int64 `json:"need"` // bytes on the disk, estimated
}

type verdict struct {
	Reason Reason `json:"reason,omitempty"` // empty: all is well
}

type end struct {
	Digest []byte `json:"digest"`
}

func writeFrame(w io.Writer, kind byte, body []byte) error {
	head := [5]byte{0: kind}
	binary.BigEndian.PutUint32(head[1:], uint32(len(body)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	_, err := w.Write(body)
	return err
}

func writeJSON(w io.Writer, kind byte, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFrame(w, kind, b)
}

// readFrame reads into buf, which it grows up to maxHeader.
func readFrame(r io.Reader, buf *[]byte) (kind byte, body []byte, err error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, fail(ReasonLost, err)
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxHeader {
		return 0, nil, fail(ReasonPeer, nil)
	}
	if int(n) > cap(*buf) {
		*buf = make([]byte, n)
	}
	body = (*buf)[:n]
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, fail(ReasonLost, err)
	}
	return head[0], body, nil
}

func readJSON(r io.Reader, want byte, v any) error {
	var buf []byte
	kind, body, err := readFrame(r, &buf)
	if err != nil {
		return err
	}
	if kind != want || json.Unmarshal(body, v) != nil {
		return fail(ReasonPeer, nil)
	}
	return nil
}

// progress is what a run has done so far, for its reports.
type progress struct{ items, files, bytes atomic.Int64 }

func (p *progress) add(it item) {
	p.items.Add(1)
	if it.Kind == kindFile {
		p.files.Add(1)
		p.bytes.Add(it.Size)
	}
}

func (p *progress) counts() Counts {
	return Counts{Items: p.items.Load(), Files: p.files.Load(), Bytes: p.bytes.Load()}
}

// source is the old volume. The app may be using it: whatever changes during
// the copy is found by the second look.
type source struct {
	root  *os.Root
	max   int64
	looks looks
}

func (s *source) walker() *walker { return &walker{root: s.root, max: s.max, changing: true} }

// survey looks at everything once and refuses what a copy is not for.
func (s *source) survey() (survey, Counts, error) {
	w := s.walker()
	var need, files, size int64
	err := w.walk(func(e entry) error {
		top, below, deep := strings.Cut(e.path, "/")
		if top == MarkerName {
			return fail(ReasonMarker, nil)
		}
		if path.Base(e.path) == "PG_VERSION" && (!deep || !strings.Contains(below, "/")) {
			return fail(ReasonPostgres, nil)
		}
		need += blockSize
		if e.fi.Mode().IsRegular() && w.first(e.path, e.fi) == "" {
			files++
			size += e.fi.Size()
			need += (e.fi.Size() + blockSize - 1) / blockSize * blockSize
		}
		// Opened for its attributes, whose number the person is shown.
		if e.fi.Mode().IsRegular() || e.fi.IsDir() {
			return s.countAttrs(w, e)
		}
		return nil
	})
	c := w.counts
	c.Files, c.Bytes, c.Changed = files, size, 0
	return survey{Items: c.Items, Need: need}, c, err
}

func (s *source) countAttrs(w *walker, e entry) error {
	seen := w.seen
	w.seen = map[inode]string{} // the walk's own first look must not hide it here
	o, err := w.open(e)
	w.seen = seen
	if errors.Is(err, errVanished) {
		return nil
	}
	if err != nil {
		return err
	}
	return o.f.Close()
}

// send writes every item to dst and remembers how each looked.
func (s *source) send(dst io.Writer, p *progress) (Counts, error) {
	w := s.walker()
	s.looks = looks{}
	out := bufio.NewWriterSize(dst, copyBuffer)
	buf := make([]byte, copyBuffer)
	all := newDigest()
	err := w.walk(func(e entry) error {
		o, err := w.open(e)
		if errors.Is(err, errVanished) {
			return nil // the second look counts it
		}
		if err != nil {
			return err
		}
		if o.f != nil {
			defer o.f.Close()
		}
		s.looks.add(e.path, o.fi)
		header, err := o.item.encode()
		if err != nil {
			return err
		}
		if err := writeFrame(out, frameItem, header); err != nil {
			return fail(ReasonLost, err)
		}
		var content []byte
		if o.item.Kind == kindFile {
			h := sha256.New()
			if err := sendFile(io.MultiWriter(out, h), o, buf); err != nil {
				return err
			}
			content = h.Sum(nil)
		}
		all.add(header, content)
		p.add(o.item)
		return nil
	})
	if err != nil {
		return Counts{}, err
	}
	if err := writeJSON(out, frameEnd, end{Digest: all.sum()}); err != nil {
		return Counts{}, fail(ReasonLost, err)
	}
	if err := out.Flush(); err != nil {
		return Counts{}, fail(ReasonLost, err)
	}
	c := p.counts()
	c.Skipped, c.NotKept = w.counts.Skipped, w.counts.NotKept
	return c, nil
}

// sendFile sends exactly the announced size. A file that became shorter ends
// in zeros: the second look finds it.
func sendFile(dst io.Writer, o opened, buf []byte) error {
	src := &readErr{r: o.f}
	if _, err := readFile(dst, src, o.item.Size, buf); err != nil {
		if src.err != nil {
			return fail(ReasonRead, err)
		}
		return fail(ReasonLost, err)
	}
	return nil
}

// readErr tells a failed read from a failed write.
type readErr struct {
	r   io.Reader
	err error
}

func (r *readErr) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// lookAgain counts what changed since send.
func (s *source) lookAgain() (int64, error) { return s.looks.changed(s.walker()) }

func equalSums(a, b []byte) bool { return len(a) == sha256.Size && bytes.Equal(a, b) }
