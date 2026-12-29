package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/volumecopy"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// What the two containers of a copy ask (api-v1 v1.141): each reports how far
// it is and learns what to do next. A report is data: numbers, words of a fixed
// list and one public key.

const (
	copyJobURL = "/v1/volume-copy-jobs/current"
	// copyCertBack is how much earlier than now a certificate is valid, for
	// clocks that differ a little. The reason volumecopy.ReasonClock names it.
	copyCertBack = 5 * time.Minute
)

// copyJobRule bounds the calls of one address before a token is looked up: a
// guard of the store, far above what the containers of one host send (one call
// every two seconds each).
var copyJobRule = ratelimit.Rule{Kind: "volume-copy-job", Window: time.Minute, Limit: 600}

func (s *Server) handleVolumeCopyJob(w http.ResponseWriter, r *http.Request) {
	if ok, _ := s.limitAllow(r.Context(), &s.copyJobLimits, copyJobRule, s.clientIP(r)); !ok {
		writeRateLimited(w)
		return
	}
	token := r.Header.Get(volumecopy.TokenHeader)
	var rep volumecopy.Report
	if !decodeJSON(w, r, &rep) {
		return
	}
	if token == "" || !rep.Valid() || !validCopyKey(rep) {
		writeCode(w, "bad_request", "invalid report")
		return
	}
	hash := secret.Hash(token)
	c, err := s.Store.VolumeCopyByToken(r.Context(), hash)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	routed := false
	if c.Route == store.VolumeRouteOn && c.SideOf(hash) != c.Listens {
		if routed, err = s.edgeSettled(r.Context(), c.Side(c.Listens).HostID); err != nil {
			s.writeErr(w, err, false)
			return
		}
	}
	var answer volumecopy.Answer
	_, err = s.changeCopy(r.Context(), c.ID, func(c *store.VolumeCopy) error {
		side := c.SideOf(hash)
		if side == "" {
			return store.ErrNotFound // the container was replaced meanwhile
		}
		var err error
		answer, err = stepCopy(c, side, rep, routed, s.now())
		return err
	})
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	body, err := json.Marshal(answer)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// validCopyKey takes a plain Ed25519 key in the one form that the program
// writes. Only a failure before the key was made comes without one.
func validCopyKey(rep volumecopy.Report) bool {
	if rep.Key == "" {
		return rep.State == volumecopy.StateFailed
	}
	key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(rep.Key))
	return err == nil && len(rest) == 0 && key.Type() == ssh.KeyAlgoED25519 && rep.Key == publicKeyText(key)
}

func publicKeyText(key ssh.PublicKey) string {
	return strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(key)), "\n")
}

// stepCopy takes the report of one side into c and says what that side does
// next. routed says that the host's web proxy has the temporary route. It is
// called with the row locked, so nothing it decides on can change meanwhile,
// and what it answers is stored before it is sent.
func stepCopy(c *store.VolumeCopy, name string, rep volumecopy.Report, routed bool, now time.Time) (volumecopy.Answer, error) {
	side := c.Side(name)
	side.SeenAt = &now
	if c.State == store.RunRunning && !side.Cleanup && rep.Key != "" {
		switch side.Key {
		case "":
			side.Key = rep.Key
		case rep.Key:
		default:
			endCopy(c, reasonCopyKey, now)
		}
	}
	takeReport(c, name, rep, now)
	if !c.Active() {
		return volumecopy.Answer{Do: lastWord(*c, name)}, nil
	}
	wait := volumecopy.Answer{Do: volumecopy.DoWait}
	peer := c.Side(otherSide(name))
	switch rep.State {
	case volumecopy.StateStarted:
		if side.Key == "" || peer.Key == "" {
			return wait, nil
		}
		if c.Certificate == "" {
			if err := signCopy(c, now); err != nil {
				return wait, err
			}
		}
		if name == c.Listens {
			return volumecopy.Answer{Do: volumecopy.DoConnect, SigningKey: c.SigningKey}, nil
		}
		if !routed {
			return wait, nil
		}
		return volumecopy.Answer{Do: volumecopy.DoConnect, PeerKey: peer.Key, Certificate: c.Certificate, URL: "https://" + c.Hostname + c.Path}, nil
	case volumecopy.StateChecked:
		if c.Step != store.VolumeCopyCopy {
			return wait, nil
		}
		if name == volumecopy.SideNew {
			c.Target = store.VolumeFilling
		}
		return volumecopy.Answer{Do: volumecopy.DoCopy}, nil
	}
	return wait, nil
}

// takeReport stores how far a side is and draws the copy's next step or its end
// from it. The same report also comes as the last line of a container.
func takeReport(c *store.VolumeCopy, name string, rep volumecopy.Report, now time.Time) {
	side := c.Side(name)
	if rep.State.Rank() < side.State.Rank() || side.State.Rank() == volumecopy.StateDone.Rank() {
		return // late, or the container's last word again
	}
	side.State = rep.State
	if !side.Cleanup {
		side.Reason, side.Counts = rep.Reason, rep.Counts
	}
	if name == volumecopy.SideNew && c.Target == store.VolumeFilling {
		switch {
		case rep.State == volumecopy.StateDone && !c.Active():
			c.Target = store.VolumeClean
		case rep.Reason == volumecopy.ReasonForeign, rep.Reason == volumecopy.ReasonNotEmpty:
			// Something of somebody else is in it, so nobody may empty it.
			c.Target = store.VolumeForeign
		}
	}
	if c.State != store.RunRunning {
		return
	}
	both := func(state volumecopy.State) bool { return c.Old.State == state && c.New.State == state }
	switch {
	case rep.State == volumecopy.StateFailed:
		endCopy(c, string(rep.Reason), now)
	case rep.State == volumecopy.StateDone:
		endCopy(c, reasonRunCrashed, now) // nobody told it to end
	case both(volumecopy.StateChecked) && c.Step == store.VolumeCopyCheck:
		if c.Old.Counts.Items <= 1 { // only its top folder
			endCopy(c, reasonCopyNothing, now)
			return
		}
		c.Step = store.VolumeCopyStop
	case both(volumecopy.StateCopied):
		reason := ""
		if c.Mode == store.VolumeCopyFinal && c.Old.Counts.Changed > 0 {
			reason = reasonCopyChanged
		}
		endCopy(c, reason, now)
	}
}

// endCopy ends an active copy: good without a reason. What is left to do is
// read from the row by tidyCopy.
func endCopy(c *store.VolumeCopy, reason string, now time.Time) {
	c.State, c.Reason, c.FinishedAt, c.Wait = store.RunSucceeded, reason, &now, ""
	if reason != "" {
		c.State = store.RunFailed
	}
	if c.Route == store.VolumeRouteOn {
		c.Route = store.VolumeRouteOff
	}
	for i := range c.Held {
		if h := &c.Held[i]; reason == "" && h.State == store.HeldStopped {
			h.State = store.HeldLeft
		}
	}
}

// lastWord is what a side of a copy that ended does. Only the stored outcome
// decides about the new volume: after a good final copy the marker goes and
// never a file, else everything that this copy wrote.
func lastWord(c store.VolumeCopy, name string) volumecopy.Do {
	switch {
	case name == volumecopy.SideOld || c.Target != store.VolumeFilling:
		return volumecopy.DoStop
	case c.State == store.RunSucceeded && c.Mode == store.VolumeCopyFinal:
		return volumecopy.DoFinish
	}
	return volumecopy.DoEmpty
}

func otherSide(name string) string {
	if name == volumecopy.SideOld {
		return volumecopy.SideNew
	}
	return volumecopy.SideOld
}

// signCopy makes the copy's own signing key, signs its one certificate, for the
// side that connects, and forgets the private half. The store keeps the first
// result only.
func signCopy(c *store.VolumeCopy, now time.Time) error {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.Side(otherSide(c.Listens)).Key))
	if err != nil {
		return err
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return err
	}
	cert := &ssh.Certificate{
		Key: key, CertType: ssh.UserCert, KeyId: c.ID.String(), ValidPrincipals: []string{c.ID.String()},
		ValidAfter: uint64(now.Add(-copyCertBack).Unix()), ValidBefore: uint64(now.Add(time.Duration(c.LimitSec) * time.Second).Unix()),
	}
	if err := cert.SignCert(rand.Reader, signer); err != nil {
		return err
	}
	c.SigningKey, c.Certificate = publicKeyText(signer.PublicKey()), publicKeyText(cert)
	return nil
}

// changeCopy changes one copy and sees to what follows from it: the route of a
// copy that ended, its audit row, and the next sweep.
func (s *Server) changeCopy(ctx context.Context, id uuid.UUID, change func(*store.VolumeCopy) error) (store.VolumeCopy, error) {
	var was store.VolumeCopy
	c, err := s.Store.UpdateVolumeCopy(ctx, id, func(c *store.VolumeCopy) error {
		was = c.Clone()
		return change(c)
	})
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.logger().Error("volume copy not stored", "copy", id.String(), "sqlstate", dbErrCode(err))
		}
		return c, err
	}
	if c.Route != was.Route {
		s.kickEdge(c.Side(c.Listens).HostID, false)
	}
	if was.Active() && !c.Active() {
		s.auditCopied(context.WithoutCancel(ctx), c)
	}
	if c.State != was.State || c.Step != was.Step || c.Target != was.Target {
		s.wakeDatabases()
	}
	return c, nil
}

// copyFailure is the reason to show: when a side only noticed that the other
// one ended, that one's own reason says more.
func copyFailure(c store.VolumeCopy) string {
	weak := []string{string(volumecopy.ReasonPeer), string(volumecopy.ReasonLost), string(volumecopy.ReasonStopped)}
	if !slices.Contains(weak, c.Reason) {
		return c.Reason
	}
	for _, side := range []store.VolumeCopySide{c.New, c.Old} {
		if side.Reason != "" && !slices.Contains(weak, string(side.Reason)) {
			return string(side.Reason)
		}
	}
	return c.Reason
}
