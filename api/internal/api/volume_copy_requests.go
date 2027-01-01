package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/volumecopy"
)

// Volume copy requests (api-v1 v1.141): an agent proposes to copy a volume of
// an entry to another host, and the person who asked approves on the console
// page /copy-volume/<id> with a passkey check. Approve checks everything again.

const (
	msgCopyMode     = "mode must be rehearsal or final"
	msgCopyHosts    = "from_host_id and to_host_id must be two hosts that the project may deploy to"
	msgCopyVolume   = "volume must be the name of a volume in the entry's spec"
	msgCopyToVolume = "to_volume must be a valid volume name"
	msgCopyKind     = "only an entry that runs an image has volumes"
	msgCopyNoWay    = "neither host can take a connection from the other: turn on the web proxy (the edge) of one of them with propose_setup, and give the project a hostname there with set_routes"
	msgVolumeStepUp = "confirm with your passkey to copy a volume to another host"
	msgCopyGoing    = "a copy of one of these two volumes is waiting or running, or is still being tidied up"
	msgCopyShown    = "the apps that use the volume changed since the page was loaded; look at the page again"
)

// volumeCopyRequestView is the VolumeCopyRequest object. It has no reason.
type volumeCopyRequestView struct {
	RequestID string    `json:"request_id"`
	State     string    `json:"state"`
	ProjectID uuid.UUID `json:"project_id"`
	store.VolumeCopyAsk
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	DoneAt    *time.Time `json:"done_at"`
	// Copy is null until the request is approved.
	Copy *volumeCopyView `json:"copy"`
}

// volumeCopyView is an approved copy.
type volumeCopyView struct {
	// State is queued, running, succeeded or failed; Step is check, stop or
	// copy: the one that is going on or was the last.
	State string `json:"state"`
	Step  string `json:"step"`
	// Wait says why a queued copy has not started, Reason why it failed.
	Wait       *noted     `json:"wait"`
	Reason     *noted     `json:"reason"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	// Read is what the old host has read so far, Written what the new one
	// wrote or, at the end, compared.
	Read    volumecopy.Counts `json:"read"`
	Written volumecopy.Counts `json:"written"`
	// Services is what a final copy stops on the old host.
	Services []heldView `json:"services"`
	// NewVolume is untouched, held, ready, emptied, left_alone or unknown.
	NewVolume string `json:"new_volume"`
	// Tidying: the copy ended, and something of it is still to be removed.
	Tidying bool `json:"tidying"`
}

func viewVolumeCopy(c store.VolumeCopy) *volumeCopyView {
	v := &volumeCopyView{State: c.State, Step: c.Step, Wait: note(c.Wait, runWaits), CreatedAt: c.CreatedAt.UTC(),
		StartedAt: utcPtr(c.StartedAt), FinishedAt: utcPtr(c.FinishedAt), Read: c.Old.Counts, Written: c.New.Counts,
		Services: viewHeld(c.Held), NewVolume: "untouched", Tidying: c.Open && !c.Active()}
	if c.Reason != "" {
		v.Reason = copyReason(copyFailure(c))
	}
	switch c.Target {
	case store.VolumeFilling:
		v.NewVolume = "held"
	case store.VolumeClean:
		v.NewVolume = "emptied"
		if c.State == store.RunSucceeded && c.Mode == store.VolumeCopyFinal {
			v.NewVolume = "ready"
		}
	case store.VolumeForeign:
		v.NewVolume = "left_alone"
	case store.VolumeLost:
		v.NewVolume = "unknown"
	}
	return v
}

// volumeCopyID is the id of the copy that the request of hash starts.
func volumeCopyID(hash []byte) uuid.UUID {
	return uuid.NewSHA1(uuid.Nil, append([]byte("volume-copy:"), hash...))
}

func (s *Server) viewVolumeCopyRequest(ctx context.Context, own ownedRequest[store.VolumeCopyRequest], state string, done *time.Time) (volumeCopyRequestView, error) {
	req := own.req
	v := volumeCopyRequestView{RequestID: own.id, State: state, ProjectID: req.ProjectID, VolumeCopyAsk: req.VolumeCopyAsk,
		CreatedAt: req.CreatedAt.UTC(), ExpiresAt: req.ExpiresAt.UTC(), DoneAt: utcPtr(done)}
	c, err := s.Store.GetVolumeCopy(ctx, volumeCopyID(own.hash))
	if errors.Is(err, store.ErrNotFound) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	v.Copy = viewVolumeCopy(c)
	return v, nil
}

func (s *Server) writeVolumeCopyRequest(w http.ResponseWriter, r *http.Request, own ownedRequest[store.VolumeCopyRequest], state string, done *time.Time) {
	v, err := s.viewVolumeCopyRequest(r.Context(), own, state, done)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	writeOK(w, http.StatusOK, v)
}

// copyHost is one of the two hosts on the page.
type copyHost struct {
	ID uuid.UUID `json:"id"`
	// Name is empty when the project may not deploy to the host any more.
	Name string `json:"name"`
	// Missing is what the host lacks for a copy.
	Missing []noted `json:"missing"`

	arch string
	host store.Host
}

func (s *Server) viewCopyHost(ctx context.Context, projectID uuid.UUID, slug string, id uuid.UUID) (copyHost, error) {
	v := copyHost{ID: id, Missing: []noted{}}
	host, err := s.Store.GetHost(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		v.Missing = append(v.Missing, *copyReason(reasonRunHostGone))
		return v, nil
	}
	if err != nil {
		return v, err
	}
	blocks, _, err := s.imageBlocks(ctx, projectID, slug, host, copyImage)
	if err != nil {
		return v, err
	}
	for _, code := range blocks {
		v.Missing = append(v.Missing, *copyReason(code))
	}
	if !slices.Contains(blocks, reasonRunAccess) && !slices.Contains(blocks, reasonRunHostGone) {
		v.Name, v.arch, v.host = host.Name, host.Arch, host
	}
	return v, nil
}

// copyPlan is what a request would do now.
type copyPlan struct {
	project  store.Project
	from, to copyHost
	// listens is the name of the host that takes the connection.
	listens string
	// problem is why the copy can't be made as it is asked, or empty. What a
	// host lacks is in its Missing.
	problem string
}

// blocked is the first thing that keeps the copy from starting, or "".
func (p copyPlan) blocked() string {
	for _, host := range []copyHost{p.from, p.to} {
		if len(host.Missing) == 0 {
			continue
		}
		if host.Name == "" {
			return msgCopyHosts
		}
		return host.Name + ": " + host.Missing[0].Msg
	}
	return p.problem
}

// planCopy checks ask against what the project has now. It asks no host.
func (s *Server) planCopy(ctx context.Context, projectID uuid.UUID, ask store.VolumeCopyAsk) (copyPlan, error) {
	project, err := s.Store.GetProject(ctx, projectID)
	if err != nil {
		return copyPlan{}, err
	}
	out := copyPlan{project: project}
	if ask.FromHostID == ask.ToHostID {
		out.problem = msgCopyHosts
		return out, nil
	}
	if out.from, err = s.viewCopyHost(ctx, projectID, project.Slug, ask.FromHostID); err != nil {
		return out, err
	}
	if out.to, err = s.viewCopyHost(ctx, projectID, project.Slug, ask.ToHostID); err != nil {
		return out, err
	}
	if !project.BuiltIn.FileCopy.On() {
		out.problem = msgCopyOff
		return out, nil
	}
	if own, err := s.ownProject(ctx, projectID); err != nil || own {
		out.problem = copyReason(reasonCopyDeploybot).Msg
		return out, err
	}
	entry, err := s.Store.GetCatalogEntry(ctx, projectID, ask.Entry)
	if errors.Is(err, store.ErrNotFound) {
		out.problem = "the project has no entry " + ask.Entry
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if entry.Kind != "image" {
		out.problem = msgCopyKind
		return out, nil
	}
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		return out, err
	}
	if !slices.Contains(volumeNames(img), ask.Volume) {
		out.problem = msgCopyVolume
		return out, nil
	}
	if out.from.Name == "" || out.to.Name == "" {
		return out, nil // nothing about a host that the project does not have
	}
	side, _, err := s.copyWay(ctx, projectID, ask.FromHostID, ask.ToHostID)
	if err != nil {
		return out, err
	}
	switch side {
	case "":
		out.problem = msgCopyNoWay
	case volumecopy.SideOld:
		out.listens = out.from.Name
	default:
		out.listens = out.to.Name
	}
	return out, nil
}

// copyUsers is the apps that a copy would stop, or why it could not start. It
// asks both hosts what runs.
func (s *Server) copyUsers(ctx context.Context, plan copyPlan, ask store.VolumeCopyAsk) (held []store.HeldService, problem string, err error) {
	for _, h := range []copyHost{plan.from, plan.to} {
		if s.hostStatus(h.host) != "online" {
			return nil, h.Name + ": the host is offline", nil
		}
	}
	users, block, err := s.volumeUsers(ctx, uuid.Nil, plan.project.ID, plan.project.Slug, plan.to.host, ask.ToVolume)
	switch {
	case err != nil:
		return nil, "", err
	case block != nil:
		return nil, plan.to.Name + ": " + block.msg(), nil
	case len(users) > 0:
		return nil, volumeBlock{reasonCopyInUse, users[0].Name}.msg(), nil
	case ask.Mode != store.VolumeCopyFinal:
		return nil, "", nil
	}
	held, block, err = s.volumeUsers(ctx, uuid.Nil, plan.project.ID, plan.project.Slug, plan.from.host, ask.Volume)
	if err != nil {
		return nil, "", err
	}
	if block != nil {
		return nil, plan.from.Name + ": " + block.msg(), nil
	}
	return held, "", nil
}

// handleVolumeCopyRequestCreate is POST /v1/projects/{id}/volume-copy-requests.
// A delegated session may call it: it only stores a proposal.
func (s *Server) handleVolumeCopyRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.databaseCaller(w, r, authz.CapMembers, audit.ActionVolumeCopyRequested)
	if !ok {
		return
	}
	var body struct {
		store.VolumeCopyAsk
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ask := body.VolumeCopyAsk
	if ask.ToVolume == "" {
		ask.ToVolume = ask.Volume
	}
	msg := ""
	switch {
	case ask.Mode != store.VolumeCopyRehearsal && ask.Mode != store.VolumeCopyFinal:
		msg = msgCopyMode
	case !catalog.ValidName(ask.Entry):
		msg = "invalid entry"
	case !catalog.ValidName(ask.Volume):
		msg = msgCopyVolume
	case !catalog.ValidName(ask.ToVolume):
		msg = msgCopyToVolume
	case !reasonOK(body.Reason):
		msg = msgReason
	}
	if !s.fileCopyOn(w, r.Context(), id) {
		return
	}
	if msg == "" {
		plan, err := s.planCopy(r.Context(), id, ask)
		if err != nil {
			s.writeErr(w, err, false)
			return
		}
		msg = plan.blocked()
	}
	if msg != "" {
		writeCode(w, "bad_request", msg)
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, "/copy-volume/")
	if !ok {
		writeCode(w, "unavailable", "the console address is not configured, so a link cannot be made")
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("volume copy request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	now := s.now()
	req := store.VolumeCopyRequest{VolumeCopyAsk: ask, RequestMeta: store.RequestMeta{UserID: p.User.ID, ProjectID: id, Reason: body.Reason,
		CreatedAt: now, ExpiresAt: now.Add(limits.Length(s.limitValues(), limits.CopyRequest)), Via: viaKind(p.Session.Kind)}}
	switch err := s.Store.CreateVolumeCopyRequest(r.Context(), hash, req); {
	case errors.Is(err, store.ErrTooManyVolumeCopyRequests):
		writeCode(w, "conflict", err.Error())
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(r.Context(), p, copyRequestAudit(audit.ActionVolumeCopyRequested, hash, req))
	writeOK(w, http.StatusCreated, map[string]any{"request_id": plain, "url": prefix + plain, "expires_at": req.ExpiresAt.UTC()})
}

func copyRequestAudit(action string, hash []byte, req store.VolumeCopyRequest) store.AuditRow {
	return store.AuditRow{ProjectID: idPtr(req.ProjectID), HostID: idPtr(req.ToHostID), Action: action, Detail: map[string]any{
		"entry": req.Entry, "volume": req.Volume, "to_volume": req.ToVolume, "mode": req.Mode, "request": auditRequestRef(hash)}}
}

func (s *Server) loadOwnVolumeCopyRequest(w http.ResponseWriter, r *http.Request, consoleOnly bool) (ownedRequest[store.VolumeCopyRequest], bool) {
	return loadOwnRequest(s, w, r, s.Store.GetVolumeCopyRequest, authz.CapMembers, consoleOnly)
}

// handleVolumeCopyRequestGet is GET /v1/volume-copy-requests/{request_id}.
func (s *Server) handleVolumeCopyRequestGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnVolumeCopyRequest(w, r, false)
	if !ok {
		return
	}
	s.writeVolumeCopyRequest(w, r, own, own.req.StateAt(s.now()), own.req.DoneAt)
}

// rehearsalView is the last good rehearsal of the same copy.
type rehearsalView struct {
	FinishedAt time.Time         `json:"finished_at"`
	Seconds    int               `json:"seconds"`
	Counts     volumecopy.Counts `json:"counts"`
}

// handleVolumeCopyRequestPage is GET /v1/volume-copy-requests/{request_id}/page.
// Console only.
func (s *Server) handleVolumeCopyRequestPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnVolumeCopyRequest(w, r, true)
	if !ok {
		return
	}
	ctx, req := r.Context(), own.req
	page := struct {
		volumeCopyRequestView
		ProjectName string   `json:"project_name"`
		OrgName     string   `json:"org_name"`
		Reason      string   `json:"reason"`
		From        copyHost `json:"from"`
		To          copyHost `json:"to"`
		// Listens is the name of the host that takes the connection.
		Listens string `json:"listens"`
		// Problem says why the copy could not start now, or is empty.
		Problem string `json:"problem"`
		// Stops is the apps that a final copy stops.
		Stops []string `json:"stops"`
		// OtherProcessor: the two hosts have different processors.
		OtherProcessor bool           `json:"other_processor"`
		Rehearsal      *rehearsalView `json:"rehearsal"`
		NeedsPasskey   bool           `json:"needs_passkey"`
		requestVia
	}{requestVia: viaOf(req.RequestMeta), Reason: req.Reason, Stops: []string{}, NeedsPasskey: true}
	err := func() (err error) {
		if page.volumeCopyRequestView, err = s.viewVolumeCopyRequest(ctx, own, req.StateAt(s.now()), req.DoneAt); err != nil {
			return err
		}
		plan, err := s.planCopy(ctx, req.ProjectID, req.VolumeCopyAsk)
		if err != nil {
			return err
		}
		org, err := s.Store.GetOrg(ctx, plan.project.OrgID)
		if err != nil {
			return err
		}
		page.ProjectName, page.OrgName = plan.project.Name, org.Name
		page.From, page.To, page.Listens = plan.from, plan.to, plan.listens
		page.OtherProcessor = plan.from.arch != "" && plan.to.arch != "" && plan.from.arch != plan.to.arch
		if page.State != store.RequestPending {
			return nil // what it does and did is in the copy
		}
		page.Problem = plan.problem
		if plan.blocked() == "" {
			held, problem, err := s.copyUsers(ctx, plan, req.VolumeCopyAsk)
			if err != nil {
				return err
			}
			page.Problem, page.Stops = problem, heldNames(held)
		}
		last, err := s.Store.LastVolumeRehearsal(ctx, req.ProjectID, req.FromHostID, req.ToHostID, req.Volume)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err == nil {
			page.Rehearsal = &rehearsalView{FinishedAt: last.FinishedAt.UTC(), Seconds: int(last.FinishedAt.Sub(*last.StartedAt) / time.Second), Counts: last.Old.Counts}
		}
		return err
	}()
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	writeOK(w, http.StatusOK, page)
}

func heldNames(held []store.HeldService) []string {
	out := []string{}
	for _, h := range held {
		out = append(out, h.Name)
	}
	slices.Sort(out)
	return out
}

// handleVolumeCopyRequestApprove is POST
// /v1/volume-copy-requests/{request_id}/approve: {stops}, the apps that the
// page showed. The route refuses delegated sessions.
func (s *Server) handleVolumeCopyRequestApprove(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnVolumeCopyRequest(w, r, true)
	if !ok || !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	var body struct {
		Stops []string `json:"stops"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx, p, req := r.Context(), own.p, own.req
	if !s.projectChangeAllowed(w, r, p, audit.ActionVolumeCopy, req.ProjectID) || !s.fileCopyOn(w, ctx, req.ProjectID) {
		return
	}
	plan, err := s.planCopy(ctx, req.ProjectID, req.VolumeCopyAsk)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	msg := plan.blocked()
	var held []store.HeldService
	if msg == "" {
		if held, msg, err = s.copyUsers(ctx, plan, req.VolumeCopyAsk); err != nil {
			s.writeErr(w, err, false)
			return
		}
	}
	slices.Sort(body.Stops)
	if msg == "" && !slices.Equal(heldNames(held), body.Stops) {
		msg = msgCopyShown
	}
	if msg != "" {
		writeCode(w, "conflict", msg)
		return
	}
	row := copyRequestAudit(audit.ActionVolumeCopy, own.hash, req)
	row.Detail["stops"] = heldNames(held)
	if !s.passkeyChecked(w, r, p, row, msgVolumeStepUp) {
		return
	}
	now := s.now()
	err = s.Store.ApproveVolumeCopyRequest(ctx, own.hash, p.User.ID, store.VolumeCopy{
		ID: volumeCopyID(own.hash), ProjectID: req.ProjectID, Entry: req.Entry, Volume: req.Volume, ToVolume: req.ToVolume, Mode: req.Mode,
		CreatedAt: now, RequestedBy: idPtr(p.User.ID), Via: viaKind(p.Session.Kind), State: store.RunQueued, Step: store.VolumeCopyCheck,
		Old: store.VolumeCopySide{HostID: req.FromHostID}, New: store.VolumeCopySide{HostID: req.ToHostID}, Held: held, Open: true})
	switch {
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgCopyGoing)
		return
	case errors.Is(err, store.ErrServiceHeld):
		writeCode(w, "conflict", copyReason(reasonCopyHeld).Msg)
		return
	}
	if !s.requestWriteErr(w, err, "") {
		return
	}
	s.auditOK(ctx, p, row)
	s.wakeDatabases()
	s.writeVolumeCopyRequest(w, r, own, store.RequestApproved, &now)
}

// handleVolumeCopyRequestDecline is POST
// /v1/volume-copy-requests/{request_id}/decline.
func (s *Server) handleVolumeCopyRequestDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnVolumeCopyRequest(w, r, true)
	if !ok || !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	if !s.requestWriteErr(w, s.Store.DeclineVolumeCopyRequest(r.Context(), own.hash, own.p.User.ID, s.now()), "") {
		return
	}
	s.auditOK(r.Context(), own.p, copyRequestAudit(audit.ActionVolumeCopyDeclined, own.hash, own.req))
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestDeclined})
}
