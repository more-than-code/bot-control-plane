//go:build copyimage

package volumecopy

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// imageItems is the limit of the check, and the default of the API's.
const imageItems = 2_000_000

// TestImage copies a volume with two containers of the image that COPY_IMAGE
// names, as two hosts would: with Docker's usual rights, a read-only old
// volume and the memory limit. scripts/check-copy-image.sh starts it, as root.
func TestImage(t *testing.T) {
	image := os.Getenv("COPY_IMAGE")
	if image == "" || os.Geteuid() != 0 {
		t.Fatal("set COPY_IMAGE and run as root")
	}
	files := 20_000
	if n, err := strconv.Atoi(os.Getenv("COPY_IMAGE_FILES")); err == nil {
		files = n
	}
	from := bigVolume(t, files)
	for _, listens := range []string{SideOld, SideNew} {
		t.Run(listens, func(t *testing.T) {
			to := t.TempDir()
			must(t, os.Chmod(to, 0o755))
			started := time.Now()
			o := runImages(t, image, listens, from, to)
			if o.old.State != StateDone || o.new.State != StateDone {
				t.Fatalf("old %+v, new %+v\n%s\n%s", o.old, o.new, o.logs[SideOld], o.logs[SideNew])
			}
			t.Logf("%d files, %d MB in %s", o.new.Counts.Files, o.new.Counts.Bytes>>20, time.Since(started).Round(time.Second))
			if o.old.Counts.NotKept != 1 || o.old.Counts.Changed != 0 {
				t.Errorf("old side counts %+v", o.old.Counts)
			}
			sameOwners(t, from, to)
		})
	}
}

// bigVolume holds what only root can make, besides many small files.
func bigVolume(t *testing.T, files int) string {
	t.Helper()
	d := t.TempDir()
	block := []byte(strings.Repeat("0123456789abcdef", 1024))
	for i := range files {
		if i == 20_000 {
			block = block[:1] // the others are for their number only
		}
		dir := fmt.Sprintf("%s/f%03d", d, i%200)
		if i < 200 {
			must(t, os.Mkdir(dir, 0o2750))
		}
		p := fmt.Sprintf("%s/%d", dir, i)
		must(t, os.WriteFile(p, block[:i%len(block)], 0o600))
		must(t, os.Chown(p, 1000+i%7, 2000+i%5))
	}
	write(t, d+"/db", strings.Repeat("0", 200<<20), 0o600)
	must(t, os.Chown(d+"/db", 999, 999))
	write(t, d+"/helper", "x", 0o755)
	must(t, os.Chown(d+"/helper", 10001, 10001))
	must(t, os.Chmod(d+"/helper", 0o755|os.ModeSetuid|os.ModeSetgid))
	must(t, os.Symlink("db", d+"/link"))
	must(t, os.Lchown(d+"/link", 33, 33))
	// An access list for user 4242, and a file capability, which is not kept.
	acl := []byte{2, 0, 0, 0, 1, 0, 6, 0, 255, 255, 255, 255, 2, 0, 4, 0, 0x92, 0x10, 0, 0,
		4, 0, 4, 0, 255, 255, 255, 255, 16, 0, 4, 0, 255, 255, 255, 255, 32, 0, 0, 0, 255, 255, 255, 255}
	must(t, unix.Setxattr(d+"/db", "system.posix_acl_access", acl, 0))
	capability := []byte{1, 0, 0, 2, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	must(t, unix.Setxattr(d+"/f000/0", "security.capability", capability, 0))
	must(t, os.Chown(d, 999, 999))
	must(t, os.Chmod(d, 0o700))
	return d
}

func sameOwners(t *testing.T, from, to string) {
	t.Helper()
	look := func(dir string) map[string]string {
		got := map[string]string{}
		must(t, filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
			must(t, err)
			st := fi.Sys().(*syscall.Stat_t)
			acl := make([]byte, 256)
			n, _ := unix.Lgetxattr(p, "system.posix_acl_access", acl)
			rel, _ := filepath.Rel(dir, p)
			got[rel] = fmt.Sprintf("%o %d:%d %x", st.Mode, st.Uid, st.Gid, acl[:max(n, 0)])
			if fi.Mode()&os.ModeSymlink == 0 {
				got[rel] += fi.ModTime().String()
			}
			return nil
		}))
		return got
	}
	a, b := look(from), look(to)
	if len(a) != len(b) {
		t.Errorf("%d items, copied as %d", len(a), len(b))
	}
	for p := range a {
		if a[p] != b[p] {
			t.Errorf("%s: %s, copied as %s", p, a[p], b[p])
		}
	}
	if out, err := exec.Command("diff", "-r", "--no-dereference", from, to).CombinedOutput(); err != nil {
		t.Errorf("diff: %.500s", out)
	}
}

func runImages(t *testing.T, image, listens, from, to string) outcome {
	t.Helper()
	a := &lead{listens: listens, final: DoFinish}
	a.reset(t)
	api := httptest.NewTLSServer(a)
	defer api.Close()
	inner, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(ListenPort))
	proxy := httptest.NewUnstartedServer(httputil.NewSingleHostReverseProxy(inner))
	proxy.Config.ErrorLog = quiet
	proxy.StartTLS()
	defer proxy.Close()
	a.url = proxy.URL + testPath
	ca := t.TempDir() + "/ca.pem"
	must(t, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw}), 0o644))

	mb, goLimit := Memory(imageItems)
	imageMemory := strconv.Itoa(mb) + "m"
	names := map[string]string{}
	start := func(side, volume string) {
		names[side] = "copy-image-check-" + side
		path := ""
		if side == listens {
			path = testPath
		}
		args := []string{"run", "-d", "--name", names[side], "--network", "host", "--memory", imageMemory, "--memory-swap", imageMemory,
			"--security-opt", "no-new-privileges", "-v", volume, "-v", ca + ":/ca.pem:ro", "-e", "SSL_CERT_FILE=/ca.pem"}
		for k, v := range map[string]string{EnvSide: side, EnvID: testID, EnvAPILink: api.URL + "/", EnvAPIToken: side, EnvPath: path,
			EnvTimeoutSec: "600", EnvHeartbeatSec: "20", EnvMaxItems: strconv.Itoa(imageItems), EnvReservePct: "10",
			"GOMEMLIMIT": strconv.FormatInt(goLimit, 10)} {
			args = append(args, "-e", k+"="+v)
		}
		if out, err := exec.Command("docker", append(args, image)...).CombinedOutput(); err != nil {
			t.Fatalf("start %s: %s", side, out)
		}
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", names[side]).Run() })
	}
	start(SideOld, from+":"+VolumeDir+":ro")
	start(SideNew, to+":"+VolumeDir)
	checkRights(t, names)

	o := outcome{logs: map[string]string{}}
	for side, rep := range map[string]*Report{SideOld: &o.old, SideNew: &o.new} {
		_ = exec.Command("docker", "wait", names[side]).Run()
		out, _ := exec.Command("docker", "logs", names[side]).CombinedOutput()
		o.logs[side] = string(out)
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		_ = json.Unmarshal([]byte(strings.TrimPrefix(lines[len(lines)-1], resultPrefix)), rep)
		_ = exec.Command("docker", "rm", "-f", names[side]).Run()
	}
	return o
}

// checkRights reads what the running programs may still do.
func checkRights(t *testing.T, names map[string]string) {
	t.Helper()
	time.Sleep(time.Second) // the API is asked every two seconds, so both still run
	for side, want := range map[string]string{SideOld: "0000000000000002", SideNew: "000000000000001b"} {
		out, err := exec.Command("docker", "inspect", "--format", "{{.State.Pid}}", names[side]).Output()
		must(t, err)
		tasks, _ := filepath.Glob("/proc/" + strings.TrimSpace(string(out)) + "/task/*/status")
		if len(tasks) == 0 {
			t.Fatalf("the %s side does not run", side)
		}
		for _, task := range tasks {
			status, _ := os.ReadFile(task)
			for _, set := range []string{"CapPrm:\t", "CapEff:\t"} {
				if !strings.Contains(string(status), set+want) {
					t.Fatalf("the %s side has other rights than %s:\n%s", side, want, status)
				}
			}
		}
	}
}
