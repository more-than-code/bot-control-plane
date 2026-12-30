package db

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// enrollCode is a fresh XXXX-XXXX user code, unique enough across runs on
// the shared test database.
func enrollCode(t *testing.T) string {
	t.Helper()
	c, err := secret.NewUserCode()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (p parity) openEnroll(addr, hostname string, at time.Time) (store.EnrollRequest, []byte) {
	p.t.Helper()
	_, hash, _ := secret.NewToken()
	r, created, err := p.st.OpenEnrollRequest(p.ctx, store.EnrollRequest{
		ID: uuid.New(), Hash: hash, UserCode: enrollCode(p.t), Hostname: hostname + "-" + p.tag,
		OS: "linux", Arch: "arm64", AgentVersion: "0.2.22", AlwaysOn: true, RemoteAddr: addr,
		CreatedAt: at, ExpiresAt: at.Add(15 * time.Minute),
	})
	if err != nil || !created || r.Status != store.EnrollPending {
		p.t.Fatalf("open %+v %v %v", r, created, err)
	}
	return r, hash
}

// TestParityEnrollRequests: open is idempotent per secret, counts, approve
// and deny only while pending, consume creates the host with the approved
// org, name and grant exactly once, and the sweep (api-v1 v1.70).
func TestParityEnrollRequests(t *testing.T) {
	runParity(t, func(p parity) {
		owner, member := p.user("eo"), p.user("em")
		org := p.org(owner.ID)
		if _, _, err := p.st.AddOrgMember(p.ctx, org, member.ID, store.OrgRoleMember, owner.ID, p.at); err != nil {
			p.t.Fatal(err)
		}
		pr := p.project(org, owner.ID, "en-"+p.tag)
		addr := "203.0.113." + p.tag[:3]

		r, hash := p.openEnroll(addr, "pi0", p.at)
		// Same secret again: same row, not created, fields kept.
		again, created, err := p.st.OpenEnrollRequest(p.ctx, store.EnrollRequest{
			ID: uuid.New(), Hash: hash, UserCode: enrollCode(p.t), Hostname: "other", OS: "linux", Arch: "amd64",
			AgentVersion: "9", RemoteAddr: "198.51.100.1", CreatedAt: p.at, ExpiresAt: p.at.Add(time.Hour),
		})
		if err != nil || created || again.ID != r.ID || again.UserCode != r.UserCode || again.Hostname != r.Hostname {
			p.t.Fatalf("reopen %+v %v %v", again, created, err)
		}
		// A taken user code is a conflict.
		_, h2, _ := secret.NewToken()
		if _, _, err := p.st.OpenEnrollRequest(p.ctx, store.EnrollRequest{
			ID: uuid.New(), Hash: h2, UserCode: r.UserCode, Hostname: "x", OS: "linux", Arch: "arm64", AgentVersion: "1",
			RemoteAddr: addr, CreatedAt: p.at, ExpiresAt: p.at.Add(time.Minute),
		}); !errors.Is(err, store.ErrConflict) {
			p.t.Fatalf("code clash %v", err)
		}
		from, pending, err := p.st.CountEnrollRequests(p.ctx, addr, p.at.Add(-time.Minute), p.at)
		if err != nil || from != 1 || pending < 1 {
			p.t.Fatalf("count %d %d %v", from, pending, err)
		}
		if from, _, _ := p.st.CountEnrollRequests(p.ctx, addr, p.at.Add(time.Second), p.at); from != 0 {
			p.t.Fatalf("count since later %d", from)
		}
		// An IPv6 address counts with the rest of its /64; the row keeps the
		// full address (DD hdf3).
		net64 := "2001:db8:" + p.tag[:4] + ":" + p.tag[4:8]
		six, _ := p.openEnroll(net64+"::1", "six", p.at)
		p.openEnroll(net64+":0:0:0:2", "six", p.at)
		p.openEnroll("2001:db8:"+p.tag[:4]+":ffff::1", "six", p.at)
		if from, _, err := p.st.CountEnrollRequests(p.ctx, net64+"::9", p.at.Add(-time.Minute), p.at); err != nil || from != 2 {
			p.t.Fatalf("count in the /64 %d %v", from, err)
		}
		if got, err := p.st.EnrollRequestByCode(p.ctx, six.UserCode); err != nil || got.RemoteAddr != net64+"::1" {
			p.t.Fatalf("stored address %+v %v", got, err)
		}
		got, err := p.st.EnrollRequestByCode(p.ctx, r.UserCode)
		if err != nil || got.ID != r.ID || got.RemoteAddr != addr || store.EnrollRequestStatus(got, p.at) != store.EnrollPending {
			p.t.Fatalf("by code %+v %v", got, err)
		}
		if _, err := p.st.EnrollRequestByCode(p.ctx, "BBBB-BBBB"); !errors.Is(err, store.ErrNotFound) {
			p.t.Fatalf("unknown code %v", err)
		}

		// Not approved yet: nothing to collect.
		cred := func() (uuid.UUID, []byte) { _, h, _ := secret.NewToken(); return uuid.New(), h }
		in := store.EnrollInput{NodeType: "pi", OS: "linux", Arch: "arm64", AlwaysOn: true, AgentVersion: "0.2.22"}
		cid, ch := cred()
		if _, _, err := p.st.ConsumeEnrollRequest(p.ctx, hash, in, cid, ch, p.at); !errors.Is(err, store.ErrUnauthorized) {
			p.t.Fatalf("consume pending %v", err)
		}
		// A grant in another org's project is not found.
		otherOwner := p.user("eother")
		otherPr := p.project(p.org(otherOwner.ID), otherOwner.ID, "eno-"+p.tag)
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r.UserCode, store.EnrollApproval{
			OrgID: org, By: owner.ID, Grants: []store.TokenGrant{{ProjectID: otherPr.ID, Level: "deploy"}},
		}, p.at); !errors.Is(err, store.ErrNotFound) {
			p.t.Fatalf("foreign grant %v", err)
		}
		name := "edge-" + p.tag
		ok, err := p.st.ApproveEnrollRequest(p.ctx, r.UserCode, store.EnrollApproval{
			OrgID: org, By: owner.ID, Name: &name, Grants: []store.TokenGrant{{ProjectID: pr.ID, Level: "deploy"}},
		}, p.at.Add(time.Minute))
		if err != nil || ok.Status != store.EnrollApproved || ok.OrgID == nil || *ok.OrgID != org || len(ok.Grants) != 1 || ok.Grants[0].ProjectID != pr.ID {
			p.t.Fatalf("approve %+v %v", ok, err)
		}
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r.UserCode, store.EnrollApproval{OrgID: org, By: owner.ID}, p.at); !errors.Is(err, store.ErrState) {
			p.t.Fatalf("approve twice %v", err)
		}
		if err := p.st.DenyEnrollRequest(p.ctx, r.UserCode, owner.ID, p.at); !errors.Is(err, store.ErrState) {
			p.t.Fatalf("deny approved %v", err)
		}
		// Collect: the host joins the org with the approved name and grant,
		// whatever the frame says.
		in.Name = "ignored"
		host, done, err := p.st.ConsumeEnrollRequest(p.ctx, hash, in, cid, ch, p.at.Add(2*time.Minute))
		if err != nil || host.OrgID != org || host.Name != name || host.GrantProjectID() == nil || *host.GrantProjectID() != pr.ID ||
			done.Status != store.EnrollConsumed || done.HostID == nil || *done.HostID != host.ID {
			p.t.Fatalf("consume %+v %+v %v", host, done, err)
		}
		access, err := p.st.ListHostAccess(p.ctx, host.ID)
		if err != nil || len(access) != 1 || access[0].Level != "deploy" || access[0].GrantedBy == nil || *access[0].GrantedBy != owner.ID {
			p.t.Fatalf("access %+v %v", access, err)
		}
		cid2, ch2 := cred()
		if _, _, err := p.st.ConsumeEnrollRequest(p.ctx, hash, in, cid2, ch2, p.at.Add(3*time.Minute)); !errors.Is(err, store.ErrUnauthorized) {
			p.t.Fatalf("consume twice %v", err)
		}
		if got, _ := p.st.EnrollRequestByCode(p.ctx, r.UserCode); got.Status != store.EnrollConsumed || got.HostID == nil {
			p.t.Fatalf("consumed row %+v", got)
		}

		// No name: the hostname, with a suffix when taken; no grant.
		r2, hash2 := p.openEnroll(addr, "pi0", p.at)
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r2.UserCode, store.EnrollApproval{OrgID: org, By: owner.ID}, p.at); err != nil {
			p.t.Fatal(err)
		}
		r3, hash3 := p.openEnroll(addr, "pi0", p.at)
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r3.UserCode, store.EnrollApproval{OrgID: org, By: owner.ID}, p.at); err != nil {
			p.t.Fatal(err)
		}
		cid, ch = cred()
		h2host, _, err := p.st.ConsumeEnrollRequest(p.ctx, hash2, in, cid, ch, p.at)
		if err != nil || h2host.Name != r2.Hostname || h2host.GrantProjectID() != nil {
			p.t.Fatalf("plain consume %+v %v", h2host, err)
		}
		cid, ch = cred()
		h3host, _, err := p.st.ConsumeEnrollRequest(p.ctx, hash3, in, cid, ch, p.at)
		if err != nil || h3host.Name != r3.Hostname+"-2" {
			p.t.Fatalf("suffixed consume %+v %v", h3host, err)
		}

		// Several projects (api-v1 v1.146): one bad project refuses them all,
		// and one deleted before the host connects is dropped.
		pr2, gone := p.project(org, owner.ID, "en2-"+p.tag), p.project(org, owner.ID, "en3-"+p.tag)
		several := []store.TokenGrant{{ProjectID: pr.ID, Level: "deploy"}, {ProjectID: gone.ID, Level: "deploy"}, {ProjectID: pr2.ID, Level: "metrics"}}
		r6, hash6 := p.openEnroll(addr, "pi6", p.at)
		bad := append(slices.Clone(several), store.TokenGrant{ProjectID: otherPr.ID, Level: "deploy"})
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r6.UserCode, store.EnrollApproval{OrgID: org, By: owner.ID, Grants: bad}, p.at); !errors.Is(err, store.ErrNotFound) {
			p.t.Fatalf("one foreign project %v", err)
		}
		if got, err := p.st.EnrollRequestByCode(p.ctx, r6.UserCode); err != nil || got.Status != store.EnrollPending || len(got.Grants) != 0 {
			p.t.Fatalf("a refused approval left %+v %v", got, err)
		}
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r6.UserCode, store.EnrollApproval{OrgID: org, By: owner.ID, Grants: several}, p.at); err != nil {
			p.t.Fatal(err)
		}
		if got, err := p.st.EnrollRequestByCode(p.ctx, r6.UserCode); err != nil || !slices.Equal(got.Grants, several) {
			p.t.Fatalf("stored grants %+v %v", got.Grants, err)
		}
		if err := p.st.DeleteProject(p.ctx, gone.ID, p.at); err != nil {
			p.t.Fatal(err)
		}
		cid, ch = cred()
		h6host, _, err := p.st.ConsumeEnrollRequest(p.ctx, hash6, in, cid, ch, p.at)
		if err != nil || h6host.GrantProjectID() != nil || !slices.Equal(h6host.Grants, []store.TokenGrant{several[0], several[2]}) {
			p.t.Fatalf("several consume %+v %v", h6host.Grants, err)
		}
		access, err = p.st.ListHostAccess(p.ctx, h6host.ID)
		levels := map[uuid.UUID]string{}
		for _, a := range access {
			levels[a.ProjectID] = a.Level
		}
		if err != nil || len(access) != 2 || levels[pr.ID] != "deploy" || levels[pr2.ID] != "metrics" {
			p.t.Fatalf("several access %+v %v", access, err)
		}

		// The approver is no longer an admin: the request is as good as unknown.
		r4, hash4 := p.openEnroll(addr, "pi4", p.at)
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r4.UserCode, store.EnrollApproval{OrgID: org, By: member.ID}, p.at); err != nil {
			p.t.Fatal(err)
		}
		cid, ch = cred()
		if _, _, err := p.st.ConsumeEnrollRequest(p.ctx, hash4, in, cid, ch, p.at); !errors.Is(err, store.ErrUnauthorized) {
			p.t.Fatalf("member approver %v", err)
		}

		// Deny, and expiry.
		r5, _ := p.openEnroll(addr, "pi5", p.at)
		if err := p.st.DenyEnrollRequest(p.ctx, r5.UserCode, owner.ID, p.at); err != nil {
			p.t.Fatal(err)
		}
		if got, _ := p.st.EnrollRequestByCode(p.ctx, r5.UserCode); got.Status != store.EnrollDenied {
			p.t.Fatalf("denied %+v", got)
		}
		r6, _ = p.openEnroll(addr, "pi6", p.at)
		late := p.at.Add(16 * time.Minute)
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r6.UserCode, store.EnrollApproval{OrgID: org, By: owner.ID}, late); !errors.Is(err, store.ErrState) {
			p.t.Fatalf("approve expired %v", err)
		}
		r7, hash7 := p.openEnroll(addr, "pi7", p.at)
		if _, err := p.st.ApproveEnrollRequest(p.ctx, r7.UserCode, store.EnrollApproval{OrgID: org, By: owner.ID}, p.at); err != nil {
			p.t.Fatal(err)
		}
		cid, ch = cred()
		if _, _, err := p.st.ConsumeEnrollRequest(p.ctx, hash7, in, cid, ch, p.at.Add(15*time.Minute+store.EnrollCollectGrace)); !errors.Is(err, store.ErrUnauthorized) {
			p.t.Fatalf("collect after grace %v", err)
		}
		cid, ch = cred()
		if _, _, err := p.st.ConsumeEnrollRequest(p.ctx, hash7, in, cid, ch, p.at.Add(17*time.Minute)); err != nil {
			p.t.Fatalf("collect within grace %v", err)
		}

		// The sweep: rows past their cutoff go, the rest stay.
		if err := p.st.DeleteOldEnrollRequests(p.ctx, p.at.Add(-time.Hour)); err != nil {
			p.t.Fatal(err)
		}
		if _, err := p.st.EnrollRequestByCode(p.ctx, r6.UserCode); err != nil {
			p.t.Fatalf("swept too early %v", err)
		}
		if err := p.st.DeleteOldEnrollRequests(p.ctx, p.at.Add(time.Hour)); err != nil {
			p.t.Fatal(err)
		}
		for _, code := range []string{r.UserCode, r5.UserCode, r6.UserCode} {
			if _, err := p.st.EnrollRequestByCode(p.ctx, code); !errors.Is(err, store.ErrNotFound) {
				p.t.Fatalf("not swept %s %v", code, err)
			}
		}
	})
}
