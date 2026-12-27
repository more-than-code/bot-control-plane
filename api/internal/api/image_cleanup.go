package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Deleting images no container uses (api-v1 v1.89, docs/spec-host-check.md
// section 6). Org owners and admins, in the console only: an MCP session is
// refused by the route's policy. The host's root allows it in runner.toml.

const (
	// imageListWait and imageRemoveWait are how long the route waits for each
	// task: the task's budget and a margin.
	imageListWait   = 50 * time.Second
	imageRemoveWait = 65 * time.Second
	// imageResultUnknown is the audit row's result of an image when no
	// answer came: it may be deleted or not.
	imageResultUnknown = "unknown"
)

const (
	msgCleanupIDs      = "ids must be 1 to 50 different image ids, each sha256: and 64 hex digits"
	msgCleanupOld      = "Deleting images needs a newer bot-agent on this host."
	msgCleanupDisabled = "Deleting images needs image_cleanup turned on in this host's runner.toml"
	msgCleanupBusy     = "Images are already being deleted on this host; try again shortly."
	msgCleanupDeploy   = "A deploy is running on this host; try again when it has finished."
	msgCleanupTimeout  = "The host did not answer in time. Some images may already be deleted; check the host again."
	msgCleanupFailed   = "The host could not say what it deleted; check the host again."
	msgCleanupAgent    = "The host is busy; try again shortly."
)

type imageCleanupBody struct {
	IDs []string `json:"ids"`
}

type imageCleanupView struct {
	Results []agentws.ImageResult `json:"results"`
}

// auditImage is one image in the audit row, so the row still says what was
// deleted once the image is gone.
type auditImage struct {
	ID     string   `json:"id"`
	Names  []string `json:"names"`
	Result string   `json:"result"`
}

// handleImageCleanup is POST /v1/hosts/{id}/cleanup/images.
func (s *Server) handleImageCleanup(w http.ResponseWriter, r *http.Request) {
	p, host, ok := s.fetchHost(w, r)
	if !ok {
		return
	}
	if _, ok := s.gateHost(w, r, p, host, authz.CapHostAdmin, nil, nil, audit.ActionHostImageCleanup); !ok {
		return
	}
	if !s.hostChangeAllowed(w, r, p, host, audit.ActionHostImageCleanup) {
		return
	}
	if host.RevokedAt != nil {
		writeCode(w, "not_found", "not found")
		return
	}
	var body imageCleanupBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if !validCleanupIDs(body.IDs) {
		writeCode(w, "bad_request", msgCleanupIDs)
		return
	}
	// From here on the work outlives a caller who leaves: what the host
	// deletes is always audited.
	ctx := context.WithoutCancel(r.Context())
	record := func(decision, code string, images []auditImage) {
		row := hostAuditRow(host, nil, audit.ActionHostImageCleanup)
		row.Decision = decision
		if images == nil {
			images = auditImages(body.IDs, nil, nil)
		}
		row.Detail = map[string]any{"host": host.Name, "images": images}
		done := "succeeded"
		row.Result = &done
		if code != "" {
			row.Result, row.ErrorCode = &code, &code
		}
		s.auditOK(ctx, p, row)
	}
	refuse := func(status int, code, msg string) {
		record(audit.DecisionDenied, code, nil)
		write(w, status, code, msg, nil)
	}
	switch cleanupState(host) {
	case cleanupOld:
		refuse(http.StatusConflict, cleanupOld, msgCleanupOld)
		return
	case cleanupOff:
		refuse(http.StatusConflict, "cleanup_disabled", msgCleanupDisabled)
		return
	}
	if s.hostStatus(host) != "online" {
		refuse(statusFor("host_offline"), "host_offline", phrase("unavailable"))
		return
	}
	if s.Hub == nil {
		writeCode(w, "error", "internal error")
		return
	}
	if _, running := s.imageCleanupRuns.LoadOrStore(host.ID, struct{}{}); running {
		refuse(http.StatusConflict, "busy", msgCleanupBusy)
		return
	}
	defer s.imageCleanupRuns.Delete(host.ID)
	// An image a deploy has pulled but not yet started has no container, so
	// Docker would let it go.
	deploying, err := s.Store.HostImageOpRunning(ctx, host.ID, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	if deploying {
		refuse(http.StatusConflict, "busy", msgCleanupDeploy)
		return
	}

	// The names come from the host, not from the request. No list, no
	// delete: the audit row could not say what went.
	list, err := s.unusedImages(ctx, host)
	if err != nil {
		status, code, msg := dockerUsageFailure(err)
		record(audit.DecisionAllowed, code, nil)
		write(w, status, code, msg, nil)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, imageRemoveWait)
	defer cancel()
	results, err := s.Hub.RemoveImages(rctx, host, body.IDs)
	record(audit.DecisionAllowed, cleanupCode(err), auditImages(body.IDs, list.Images, results))
	if err != nil {
		status, code, msg := imageCleanupFailure(err)
		write(w, status, code, msg, nil)
		return
	}
	writeOK(w, http.StatusOK, imageCleanupView{Results: results})
}

func validCleanupIDs(ids []string) bool {
	if len(ids) < 1 || len(ids) > agentws.MaxImageCleanup {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !agentws.ValidImageID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// What the host's agent and runner.toml say about deleting images.
const (
	cleanupOn  = "on"
	cleanupOff = "off"
	cleanupOld = "agent_too_old"
)

func cleanupState(host store.Host) string {
	switch {
	case host.Programs == nil || host.Programs.ImageCleanup == nil:
		return cleanupOld
	case *host.Programs.ImageCleanup:
		return cleanupOn
	}
	return cleanupOff
}

func (s *Server) unusedImages(ctx context.Context, host store.Host) (agentws.UnusedImageList, error) {
	ctx, cancel := context.WithTimeout(ctx, imageListWait)
	defer cancel()
	list, err := s.Hub.UnusedImages(ctx, host)
	// Between two runs no container uses the backup image: it is not litter.
	list.Images = slices.DeleteFunc(list.Images, func(im agentws.UnusedImage) bool { return slices.Contains(im.Refs, backupImage) })
	return list, err
}

// auditImages pairs each id asked with its names and its result. Nil results
// mean that no answer came.
func auditImages(ids []string, known []agentws.UnusedImage, results []agentws.ImageResult) []auditImage {
	names := map[string][]string{}
	for _, im := range known {
		names[im.ID] = im.Refs
	}
	out := make([]auditImage, len(ids))
	for i, id := range ids {
		out[i] = auditImage{ID: id, Names: names[id], Result: imageResultUnknown}
		if out[i].Names == nil {
			out[i].Names = []string{}
		}
		if results != nil {
			out[i].Result = results[i].Result
		}
	}
	return out
}

func cleanupCode(err error) string {
	if err == nil {
		return ""
	}
	_, code, _ := imageCleanupFailure(err)
	return code
}

// imageCleanupFailure maps a failed delete to status, code and a fixed
// message. The agent's own text never reaches the caller.
func imageCleanupFailure(err error) (int, string, string) {
	var ce *agentws.CallError
	if errors.As(err, &ce) {
		switch ce.Agent {
		case agentws.CleanupDenied:
			return http.StatusConflict, "cleanup_disabled", msgCleanupDisabled
		case "busy":
			return http.StatusConflict, "busy", msgCleanupAgent
		}
	}
	status, code, msg := dockerUsageFailure(err)
	switch code {
	case "timeout":
		msg = msgCleanupTimeout
	case "bad_gateway":
		msg = msgCleanupFailed
	}
	return status, code, msg
}
