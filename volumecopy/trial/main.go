// Command trial runs the copy program between two test hosts before the API
// can lead it. It is not part of the product and is not merged.
//
// TRIAL: make (fill /volume with made-up files), clean (empty it), copy (one
// side of a copy; with TRIAL_LEAD=yes it also plays the API's part).
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/more-than-code/bot-control-plane/volumecopy"
	"golang.org/x/crypto/ssh"
)

func check(err error) {
	if err != nil {
		fmt.Println("trial:", err)
		os.Exit(1)
	}
}

func number(name string) int {
	n, _ := strconv.Atoi(os.Getenv(name))
	return n
}

func derive(what string) string {
	m := hmac.New(sha256.New, []byte(os.Getenv("TRIAL_SEED")))
	m.Write([]byte(what))
	return hex.EncodeToString(m.Sum(nil))
}

func main() {
	if len(os.Getenv("TRIAL_SEED")) < 16 {
		check(fmt.Errorf("no seed"))
	}
	switch os.Getenv("TRIAL") {
	case "make":
		fill()
	case "clean":
		names, err := os.ReadDir(volumecopy.VolumeDir)
		check(err)
		for _, n := range names {
			check(os.RemoveAll(volumecopy.VolumeDir + "/" + n.Name()))
		}
		fmt.Println("trial: emptied", len(names))
	case "copy":
		os.Exit(side())
	default:
		check(fmt.Errorf("no such mode"))
	}
}

func fill() {
	files, big := number("TRIAL_FILES"), number("TRIAL_BIG_MB")
	buf := make([]byte, 1<<20)
	for i := range files {
		dir := fmt.Sprintf("%s/f%03d", volumecopy.VolumeDir, i%200)
		if i < 200 {
			check(os.MkdirAll(dir, 0o750))
		}
		n := i % (24 << 10)
		_, _ = rand.Read(buf[:n])
		p := fmt.Sprintf("%s/%d", dir, i)
		check(os.WriteFile(p, buf[:n], 0o600))
		check(os.Chown(p, 1000+i%7, 2000+i%5))
	}
	f, err := os.Create(volumecopy.VolumeDir + "/big")
	check(err)
	for range big {
		_, _ = rand.Read(buf)
		_, err := f.Write(buf)
		check(err)
	}
	check(f.Close())
	_ = os.Symlink("big", volumecopy.VolumeDir+"/link")
	fmt.Println("trial: made", files, "files and", big, "MB")
}

func side() int {
	name := os.Getenv(volumecopy.EnvSide)
	host := "https://" + os.Getenv("TRIAL_HOST")
	path := "/.deploybot-copy/" + derive("path")[:32]
	env := map[string]string{
		volumecopy.EnvSide: name, volumecopy.EnvID: "trial-" + derive("id")[:16], volumecopy.EnvAPILink: host + "/lead",
		volumecopy.EnvAPIToken: derive(name), volumecopy.EnvTimeoutSec: "3000", volumecopy.EnvHeartbeatSec: "20",
		volumecopy.EnvMaxItems: "2000000", volumecopy.EnvReservePct: "10",
	}
	if os.Getenv("TRIAL_LEAD") == "yes" {
		env[volumecopy.EnvPath] = path
		l := &lead{listens: name, url: host + path, id: env[volumecopy.EnvID], last: map[string]volumecopy.Report{}}
		srv := &http.Server{Addr: ":21901", Handler: l, ReadHeaderTimeout: 10 * time.Second}
		go func() { check(srv.ListenAndServe()) }()
		defer time.Sleep(20 * time.Second) // so that the other side hears the end
	}
	check(volumecopy.DropRights(name))
	started := time.Now()
	code := volumecopy.Run(context.Background(), func(k string) string { return env[k] }, os.Stdout)
	fmt.Println("trial:", name, "ended after", time.Since(started).Round(time.Second), "with", code)
	return code
}

// lead plays the API's part, for this one copy.
type lead struct {
	listens, url, id string

	mu            sync.Mutex
	last          map[string]volumecopy.Report
	signing, cert string
	checked       time.Time
}

func (l *lead) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := ""
	for _, s := range []string{volumecopy.SideOld, volumecopy.SideNew} {
		if hmac.Equal([]byte(r.Header.Get(volumecopy.TokenHeader)), []byte(derive(s))) {
			name = s
		}
	}
	var rep volumecopy.Report
	if name == "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&rep) != nil {
		http.Error(w, "refused", http.StatusUnauthorized)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if before := l.last[name]; before.Key != "" && before.Key != rep.Key {
		http.Error(w, "refused", http.StatusConflict)
		return
	}
	if l.last[name].State != rep.State {
		fmt.Println("lead:", name, rep.State, rep.Reason, rep.Counts)
	}
	l.last[name] = rep
	_ = json.NewEncoder(w).Encode(l.next(name))
}

func (l *lead) next(name string) volumecopy.Answer {
	other := map[string]string{volumecopy.SideOld: volumecopy.SideNew, volumecopy.SideNew: volumecopy.SideOld}
	me, peer := l.last[name], l.last[other[name]]
	wait := volumecopy.Answer{Do: volumecopy.DoWait}
	switch {
	case me.State == volumecopy.StateFailed || peer.State == volumecopy.StateFailed:
		return volumecopy.Answer{Do: volumecopy.DoStop}
	case peer.Key == "":
		return wait
	case me.State == volumecopy.StateStarted:
		if l.cert == "" {
			l.sign(l.last[other[l.listens]].Key)
		}
		if name == l.listens {
			return volumecopy.Answer{Do: volumecopy.DoConnect, SigningKey: l.signing}
		}
		return volumecopy.Answer{Do: volumecopy.DoConnect, Certificate: l.cert, PeerKey: peer.Key, URL: l.url}
	case me.State == volumecopy.StateChecked:
		if peer.State == volumecopy.StateStarted {
			return wait
		}
		if l.checked.IsZero() {
			l.checked = time.Now()
		}
		// As long as an app may take to stop: is a quiet connection kept?
		if time.Since(l.checked) < time.Duration(number("TRIAL_PAUSE_SEC"))*time.Second {
			return wait
		}
		return volumecopy.Answer{Do: volumecopy.DoCopy}
	case me.State == volumecopy.StateCopying:
		return volumecopy.Answer{Do: volumecopy.DoCopy}
	case me.State == volumecopy.StateCopied && name == volumecopy.SideNew:
		if peer.State != volumecopy.StateCopied && peer.State != volumecopy.StateDone {
			return wait
		}
		if os.Getenv("TRIAL_KEEP") == "yes" {
			return volumecopy.Answer{Do: volumecopy.DoFinish}
		}
		return volumecopy.Answer{Do: volumecopy.DoEmpty}
	}
	return volumecopy.Answer{Do: volumecopy.DoStop}
}

func (l *lead) sign(key string) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	check(err)
	ca, err := ssh.NewSignerFromKey(private)
	check(err)
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	check(err)
	c := &ssh.Certificate{Key: k, CertType: ssh.UserCert, KeyId: l.id, ValidPrincipals: []string{l.id},
		ValidAfter: uint64(time.Now().Add(-5 * time.Minute).Unix()), ValidBefore: uint64(time.Now().Add(55 * time.Minute).Unix())}
	check(c.SignCert(rand.Reader, ca))
	l.signing, l.cert = string(ssh.MarshalAuthorizedKey(ca.PublicKey())), string(ssh.MarshalAuthorizedKey(c))
}
