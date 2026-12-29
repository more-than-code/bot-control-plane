package volumecopy

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { r.Close() })
	return r
}

func newSource(t *testing.T, dir string) *source { return &source{root: openRoot(t, dir), max: 1000} }

func newTarget(t *testing.T, dir string) *target {
	return &target{root: openRoot(t, dir), id: testID, max: 1000, limit: 1 << 20}
}

// hook changes the volume when the first bytes of the copy leave.
type hook struct {
	bytes.Buffer
	do func()
}

func (h *hook) Write(b []byte) (int, error) {
	if h.do != nil {
		h.do()
		h.do = nil
	}
	return h.Buffer.Write(b)
}

func TestTheSecondLookCountsWhatChanged(t *testing.T) {
	big := strings.Repeat("x", 2*copyBuffer) // so that a part leaves before the end
	for name, c := range map[string]struct {
		change func(d string) error
		want   int64
	}{
		"nothing":           {func(string) error { return nil }, 0},
		"written":           {func(d string) error { return os.WriteFile(d+"/a", []byte("other"), 0o600) }, 1},
		"same size, time":   {func(d string) error { return rewriteWithOldTime(d + "/a") }, 1},
		"mode":              {func(d string) error { return os.Chmod(d+"/a", 0o644) }, 1},
		"added":             {func(d string) error { return os.WriteFile(d+"/new", nil, 0o600) }, 2}, // the folder too
		"removed":           {func(d string) error { return os.Remove(d + "/a") }, 2},
		"later one removed": {func(d string) error { return os.Remove(d + "/z") }, 1}, // only the folder: it was never sent
	} {
		t.Run(name, func(t *testing.T) {
			d := t.TempDir()
			write(t, d+"/a", "first", 0o600)
			write(t, d+"/m", big, 0o600)
			write(t, d+"/z", "last", 0o600)
			s := newSource(t, d)
			out := &hook{do: func() { must(t, c.change(d)) }}
			if _, err := s.send(out, &progress{}); err != nil {
				t.Fatal(err)
			}
			got, err := s.lookAgain()
			must(t, err)
			if got != c.want {
				t.Errorf("%d changed, want %d", got, c.want)
			}
		})
	}
}

func rewriteWithOldTime(p string) error {
	fi, err := os.Stat(p)
	if err != nil {
		return err
	}
	return errors.Join(os.WriteFile(p, []byte("FIRST"), 0o600), os.Chtimes(p, fi.ModTime(), fi.ModTime()))
}

// A name that becomes something else between the listing and the opening is
// neither waited for nor followed.
func TestANameThatBecameSomethingElse(t *testing.T) {
	for name, replace := range map[string]func(p string) error{
		"pipe":         func(p string) error { return syscall.Mkfifo(p, 0o600) },
		"folder":       func(p string) error { return os.Mkdir(p, 0o700) },
		"inner link":   func(p string) error { return os.Symlink("other", p) },
		"another file": func(p string) error { return os.WriteFile(p, []byte("other"), 0o600) },
		"nothing":      func(string) error { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			d := t.TempDir()
			write(t, d+"/other", "other", 0o600)
			write(t, d+"/file", "file", 0o600)
			w := newSource(t, d).walker()
			w.seen = map[inode]string{}
			fi, err := w.root.Lstat("file")
			must(t, err)
			// Kept open, so that the new file cannot get the old one's inode.
			keep, err := os.Open(d + "/file")
			must(t, err)
			defer keep.Close()
			must(t, os.Remove(d+"/file"))
			must(t, replace(d+"/file"))
			done := make(chan error, 1)
			go func() {
				_, err := w.open(entry{"file", fi})
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, errVanished) {
					t.Errorf("got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("it waits")
			}
		})
	}
}

// A file that shrinks while it is sent keeps the stream in step.
func TestAFileThatShrinksIsFilledUp(t *testing.T) {
	var out bytes.Buffer
	short, err := readFile(&out, strings.NewReader("abc"), 5, make([]byte, 2))
	must(t, err)
	if !short || out.String() != "abc\x00\x00" {
		t.Errorf("short %v, sent %q", short, out.String())
	}
	out.Reset()
	short, err = readFile(&out, strings.NewReader("abcdef"), 5, make([]byte, 2))
	must(t, err)
	if short || out.String() != "abcde" {
		t.Errorf("short %v, sent %q", short, out.String())
	}
}

type part struct {
	it   item
	data string
}

func stream(t *testing.T, parts []part) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	for _, p := range parts {
		h, err := json.Marshal(p.it)
		must(t, err)
		must(t, writeFrame(&b, frameItem, h))
		b.WriteString(p.data)
	}
	must(t, writeJSON(&b, frameEnd, end{Digest: make([]byte, 32)}))
	return &b
}

// The new side checks everything by itself: the old server may be the one
// that was taken over.
func TestTheNewSideRefusesWhatDoesNotBelong(t *testing.T) {
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	it := func(kind, p string) item { return item{Path: []byte(p), Kind: kind, Mode: 0o700, UID: uid, GID: gid} }
	with := func(i item, f func(*item)) item { f(&i); return i }
	top := part{it: it(kindDir, ".")}
	file := func(p, data string) part {
		return part{with(it(kindFile, p), func(i *item) { i.Size = int64(len(data)) }), data}
	}
	link := func(kind, p, to string) part {
		return part{it: with(it(kind, p), func(i *item) { i.Link = []byte(to) })}
	}
	outside := t.TempDir()
	write(t, outside+"/victim", "untouched", 0o600)
	for name, c := range map[string]struct {
		parts []part
		want  Reason
	}{
		"good":                  {[]part{top, file("a", "x"), {it: it(kindDir, "d")}, file("d/b", "y"), link(kindHard, "d/c", "a"), file("e", "")}, ""},
		"no top folder":         {[]part{file("a", "x")}, ReasonPeer},
		"nothing":               {nil, ReasonPeer},
		"top folder twice":      {[]part{top, top}, ReasonPeer},
		"absolute":              {[]part{top, file("/a", "x")}, ReasonPeer},
		"parent":                {[]part{top, file("../a", "x")}, ReasonPeer},
		"parent inside":         {[]part{top, {it: it(kindDir, "d")}, file("d/../a", "x")}, ReasonPeer},
		"through a link":        {[]part{top, link(kindLink, "l", outside), file("l/victim", "x")}, ReasonPeer},
		"over a link":           {[]part{top, link(kindLink, "l", outside+"/victim"), file("l", "x")}, ReasonPeer},
		"folder never sent":     {[]part{top, file("d/a", "x")}, ReasonPeer},
		"folder already closed": {[]part{top, {it: it(kindDir, "d")}, file("e", ""), file("d/a", "x")}, ReasonPeer},
		"sent twice":            {[]part{top, file("a", "x"), file("a", "x")}, ReasonPeer},
		"marker":                {[]part{top, file(MarkerName, "x")}, ReasonPeer},
		"hard link outside":     {[]part{top, link(kindHard, "a", "../victim")}, ReasonPeer},
		"hard link to a link":   {[]part{top, link(kindLink, "l", outside+"/victim"), link(kindHard, "a", "l")}, ReasonPeer},
		"hard link to marker":   {[]part{top, link(kindHard, "a", MarkerName)}, ReasonPeer},
		"device":                {[]part{top, {it: it("device", "a")}}, ReasonPeer},
		"mode bits":             {[]part{top, {it: with(it(kindFile, "a"), func(i *item) { i.Mode = 0o20600 })}}, ReasonPeer},
		"negative size":         {[]part{top, {it: with(it(kindFile, "a"), func(i *item) { i.Size = -1 })}}, ReasonPeer},
		"system attribute": {[]part{top, {it: with(it(kindFile, "a"), func(i *item) {
			i.Attrs = []attr{{[]byte("security.capability"), []byte("x")}}
		})}}, ReasonPeer},
		"zero byte":      {[]part{top, file("a\x00b", "x")}, ReasonPeer},
		"more than room": {[]part{top, {it: with(it(kindFile, "a"), func(i *item) { i.Size = 1 << 21 })}}, ReasonSpace},
		"cut off":        {[]part{top, {with(it(kindFile, "a"), func(i *item) { i.Size = 1 << 19 }), "x"}}, ReasonLost},
	} {
		t.Run(name, func(t *testing.T) {
			d := t.TempDir()
			tg := newTarget(t, d)
			must(t, tg.mark())
			_, err := tg.receive(stream(t, c.parts), &progress{})
			if got := reasonOf(err); err == nil && c.want != "" || err != nil && got != c.want {
				t.Errorf("got %q (%v), want %q", got, errors.Unwrap(err), c.want)
			}
			if b, _ := os.ReadFile(outside + "/victim"); string(b) != "untouched" {
				t.Fatal("a file outside the volume was changed")
			}
			// Whatever came, the marker still allows the cleanup.
			must(t, tg.empty())
			isEmpty(t, d)
			if b, _ := os.ReadFile(outside + "/victim"); string(b) != "untouched" {
				t.Fatal("the cleanup reached outside the volume")
			}
		})
	}
	t.Run("more than room without contents", func(t *testing.T) {
		attrs := func(i *item) { i.Attrs = []attr{{[]byte("user.a"), make([]byte, 3000)}} }
		for what, one := range map[string]func(p string) part{
			"items":      func(p string) part { return part{it: it(kindDir, p)} },
			"attributes": func(p string) part { return part{it: with(it(kindDir, p), attrs)} },
			"links":      func(p string) part { return link(kindLink, p, strings.Repeat("x", 3000)) },
		} {
			tg := newTarget(t, t.TempDir())
			parts := []part{top}
			tg.limit = top.it.space()
			for i := range 10 {
				p := one("d" + strconv.Itoa(i))
				parts, tg.limit = append(parts, p), tg.limit+p.it.space()
			}
			tg.limit--
			if _, err := tg.receive(stream(t, parts), &progress{}); reasonOf(err) != ReasonSpace {
				t.Errorf("%s: got %v", what, err)
			}
			if n := int64(10 * blockSize); tg.limit < n || what != "items" && tg.limit < n+30_000 {
				t.Errorf("%s: room %d", what, tg.limit)
			}
		}
	})
	t.Run("a size that overflows", func(t *testing.T) {
		tg := newTarget(t, t.TempDir())
		huge := part{it: with(it(kindFile, "a"), func(i *item) { i.Size = math.MaxInt64 })}
		if _, err := tg.receive(stream(t, []part{top, huge}), &progress{}); reasonOf(err) != ReasonSpace {
			t.Errorf("got %v", err)
		}
	})
	t.Run("too many items", func(t *testing.T) {
		tg := newTarget(t, t.TempDir())
		tg.max = 2
		if _, err := tg.receive(stream(t, []part{top, file("a", ""), file("b", "")}), &progress{}); reasonOf(err) != ReasonItems {
			t.Errorf("got %v", err)
		}
	})
	t.Run("frame too large", func(t *testing.T) {
		tg := newTarget(t, t.TempDir())
		if _, err := tg.receive(strings.NewReader("i\xff\xff\xff\xff"), &progress{}); reasonOf(err) != ReasonPeer {
			t.Errorf("got %v", err)
		}
	})
}

func TestTheComparisonFindsEveryDifference(t *testing.T) {
	for name, change := range map[string]func(d string) error{
		"content": func(d string) error { return rewriteWithOldTime(d + "/a") },
		"mode":    func(d string) error { return os.Chmod(d+"/a", 0o644) },
		"time":    func(d string) error { return os.Chtimes(d+"/a", time.Now(), time.Now()) },
		"added":   func(d string) error { return os.WriteFile(d+"/new", nil, 0o600) },
		"removed": func(d string) error { return os.Remove(d + "/a") },
		"link":    func(d string) error { return errors.Join(os.Remove(d+"/l"), os.Symlink("b", d+"/l")) },
	} {
		t.Run(name, func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			write(t, from+"/a", "first", 0o600)
			must(t, os.Symlink("a", from+"/l"))
			var b bytes.Buffer
			_, err := newSource(t, from).send(&b, &progress{})
			must(t, err)
			tg := newTarget(t, to)
			sent, err := tg.receive(&b, &progress{})
			must(t, err)
			if _, err := tg.compare(sent); err != nil {
				t.Fatalf("an equal copy differs: %v", err)
			}
			must(t, change(to))
			if _, err := tg.compare(sent); reasonOf(err) != ReasonDiffers {
				t.Errorf("got %v", err)
			}
		})
	}
}

// What the old side announces is what the new side counts, without a reserve.
func TestBothSidesCountTheSameSpace(t *testing.T) {
	from := fullVolume(t)
	src := newSource(t, from)
	need, _, err := src.survey()
	must(t, err)
	var b bytes.Buffer
	_, err = src.send(&b, &progress{})
	must(t, err)
	for _, c := range []struct {
		limit int64
		want  Reason
	}{{need.Need, ""}, {need.Need - 1, ReasonSpace}} {
		tg := newTarget(t, t.TempDir())
		tg.limit = c.limit
		if _, err := tg.receive(bytes.NewReader(b.Bytes()), &progress{}); err != nil && reasonOf(err) != c.want || err == nil && c.want != "" {
			t.Errorf("limit %d of %d: got %v", c.limit, need.Need, err)
		}
	}
}

// The volume was empty at the check, and something else wrote to it since.
func TestAFileFromBeforeTheMarkerStays(t *testing.T) {
	d := t.TempDir()
	tg := newTarget(t, d)
	must(t, tg.check(survey{Items: 1}))
	write(t, d+"/data", "x", 0o600)
	if err := tg.mark(); reasonOf(err) != ReasonNotEmpty {
		t.Errorf("got %v", err)
	}
	if err := tg.empty(); reasonOf(err) != ReasonForeign {
		t.Errorf("got %v", err)
	}
	// Even if the run ended before it could take its marker away.
	write(t, d+"/"+MarkerName, "", 0o600)
	if err := tg.empty(); reasonOf(err) != ReasonForeign {
		t.Errorf("got %v", err)
	}
	must(t, os.Remove(d+"/"+MarkerName))
	if got := list(t, d); len(got) != 2 {
		t.Errorf("the volume holds %v", got)
	}
}

func TestAVolumeWithoutOurMarkerIsLeftAlone(t *testing.T) {
	d := t.TempDir()
	write(t, d+"/data", "x", 0o600)
	tg := newTarget(t, d)
	if err := tg.empty(); reasonOf(err) != ReasonForeign {
		t.Errorf("got %v", err)
	}
	must(t, tg.finish())
	if b, _ := os.ReadFile(d + "/data"); string(b) != "x" {
		t.Error("the file is gone")
	}
	// A volume that this copy never reached has nothing to clean.
	must(t, newTarget(t, t.TempDir()).empty())
}

func TestFinishKeepsTheVolumesOwnTime(t *testing.T) {
	d := t.TempDir()
	tg := newTarget(t, d)
	must(t, tg.mark())
	old := time.Unix(1_600_000_000, 123_456_789)
	must(t, os.Chtimes(d, old, old))
	must(t, tg.finish())
	if fi, _ := os.Stat(d); !fi.ModTime().Equal(old) {
		t.Errorf("time %v", fi.ModTime())
	}
	isEmpty(t, d)
}
