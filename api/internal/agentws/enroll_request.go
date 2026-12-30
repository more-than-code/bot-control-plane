package agentws

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// agent-protocol v1.30, api-v1 v1.70 (spec docs/spec-host-enroll-approve.md):
// a host without a join token asks to be enrolled by approval.

const (
	// EnrollRequestTTL is the default life of an enrol request.
	EnrollRequestTTL = 15 * time.Minute
	// enrollInterval is how long the agent waits before asking again.
	enrollInterval = 5
	// New requests: at most enrollPerAddr per address in enrollAddrWindow
	// (an IPv6 address counts with its /64, store.EnrollRateGroup), and
	// enrollMaxPending pending in all.
	enrollPerAddr    = 5
	enrollAddrWindow = 10 * time.Minute
	enrollMaxPending = 200
	userCodeAttempts = 5
)

var requestSecretRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// enrollInfoMax bounds the os, arch and agent_version an unauthenticated
// enroll_request may store; the approval page shows them (DD q0qn).
const enrollInfoMax = 64

// enrollInfoOK accepts an empty value or up to enrollInfoMax printable ASCII
// characters without spaces, as an agent sends ("linux", "arm64", "0.2.22").
func enrollInfoOK(v string) bool {
	if len(v) > enrollInfoMax {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] <= ' ' || v[i] > '~' {
			return false
		}
	}
	return true
}

// EnrollConfig turns enrol by approval on. VerificationURI is the console's
// /enroll page; empty, or Off, answers every enroll_request unsupported.
type EnrollConfig struct {
	Off             bool
	VerificationURI string
	TTL             time.Duration
	// TrustedProxy is BOT_API_TRUSTED_PROXY: its X-Forwarded-For is the
	// agent's address.
	TrustedProxy string
}

// SetEnroll sets the enrol-by-approval config. Call before serving.
func (h *Hub) SetEnroll(c EnrollConfig) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.enrollCfg = c
}

func (h *Hub) enrollConfig() EnrollConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.enrollCfg
}

// agentAddr is the agent's address, as the API's clientIP decides it.
func agentAddr(r *http.Request, trusted string) string {
	return config.CallerAddr(r, trusted)
}

// VerificationComplete is uri with ?code= (or &code=) for the user code.
func VerificationComplete(uri, code string) string {
	sep := "?"
	if strings.Contains(uri, "?") {
		sep = "&"
	}
	return uri + sep + "code=" + url.QueryEscape(code)
}

func (h *Hub) enrollRequest(ac *agentConn, f frame, addr string) {
	cfg := h.enrollConfig()
	if cfg.Off || cfg.VerificationURI == "" {
		ac.fail(websocket.StatusPolicyViolation, "unsupported", "enrol by approval is off on this server")
		return
	}
	if !requestSecretRe.MatchString(f.RequestSecret) || !store.ValidHostName(f.Hostname) ||
		!enrollInfoOK(f.OS) || !enrollInfoOK(f.Arch) || !enrollInfoOK(f.AgentVersion) {
		ac.fail(websocket.StatusPolicyViolation, "bad_request", "invalid enroll_request")
		return
	}
	hash := secret.Hash(f.RequestSecret)
	now := h.now()
	r, err := h.st.EnrollRequestByHash(ac.parent, hash)
	if errors.Is(err, store.ErrNotFound) {
		r, err = h.openEnrollRequest(ac, f, hash, addr, cfg, now)
		if err != nil {
			return
		}
	} else if err != nil {
		h.log.Error("enrol request lookup failed")
		ac.fail(websocket.StatusInternalError, "error", "unavailable")
		return
	}
	switch store.EnrollRequestStatus(r, now) {
	case store.EnrollPending:
		err := ac.writeThenClose(enrollPendingFrame{
			V:                       1,
			Type:                    "enroll_pending",
			UserCode:                r.UserCode,
			VerificationURI:         cfg.VerificationURI,
			VerificationURIComplete: VerificationComplete(cfg.VerificationURI, r.UserCode),
			ExpiresAt:               r.ExpiresAt.UTC().Format(time.RFC3339),
			Interval:                enrollInterval,
		}, websocket.StatusNormalClosure, "")
		if err != nil {
			h.log.Error("enroll_pending write failed")
		}
	case store.EnrollApproved:
		h.collectEnrollRequest(ac, f, hash, now)
	case store.EnrollDenied:
		ac.fail(websocket.StatusPolicyViolation, "access_denied", "the enrol request was denied")
	case store.EnrollExpired:
		ac.fail(websocket.StatusPolicyViolation, "expired_token", "the enrol request expired")
	default:
		ac.fail(websocket.StatusPolicyViolation, "unauthenticated", "unauthenticated")
	}
}

func (h *Hub) openEnrollRequest(ac *agentConn, f frame, hash []byte, addr string, cfg EnrollConfig, now time.Time) (store.EnrollRequest, error) {
	fromAddr, pending, err := h.st.CountEnrollRequests(ac.parent, addr, now.Add(-enrollAddrWindow), now)
	if err != nil {
		h.log.Error("enrol request count failed")
		ac.fail(websocket.StatusInternalError, "error", "unavailable")
		return store.EnrollRequest{}, err
	}
	if fromAddr >= enrollPerAddr || pending >= enrollMaxPending {
		ac.fail(websocket.StatusPolicyViolation, "rate_limited", "too many enrol requests; try again later")
		return store.EnrollRequest{}, store.ErrConflict
	}
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = EnrollRequestTTL
	}
	for i := 0; i < userCodeAttempts; i++ {
		code, err := secret.NewUserCode()
		if err != nil {
			break
		}
		r, _, err := h.st.OpenEnrollRequest(ac.parent, store.EnrollRequest{
			ID:           uuid.New(),
			Hash:         hash,
			UserCode:     code,
			Hostname:     f.Hostname,
			OS:           f.OS,
			Arch:         f.Arch,
			AgentVersion: f.AgentVersion,
			AlwaysOn:     f.AlwaysOn,
			RemoteAddr:   addr,
			CreatedAt:    now,
			ExpiresAt:    now.Add(ttl),
		})
		if errors.Is(err, store.ErrConflict) {
			continue
		}
		if err != nil {
			break
		}
		return r, nil
	}
	h.log.Error("enrol request open failed")
	ac.fail(websocket.StatusInternalError, "error", "unavailable")
	return store.EnrollRequest{}, store.ErrConflict
}

func (h *Hub) collectEnrollRequest(ac *agentConn, f frame, hash []byte, now time.Time) {
	plain, credHash, err := secret.NewToken()
	if err != nil {
		ac.fail(websocket.StatusInternalError, "error", "unavailable")
		return
	}
	credID := uuid.New()
	nodeType := "pi"
	if !f.AlwaysOn {
		nodeType = "workstation"
	}
	host, r, err := h.st.ConsumeEnrollRequest(ac.parent, hash, store.EnrollInput{
		NodeType:     nodeType,
		OS:           f.OS,
		Arch:         f.Arch,
		AlwaysOn:     f.AlwaysOn,
		AgentVersion: f.AgentVersion,
	}, credID, credHash, now)
	if err != nil {
		if errors.Is(err, store.ErrUnauthorized) {
			// The org went away, or the approver is no longer its admin.
			ac.fail(websocket.StatusPolicyViolation, "access_denied", "the enrol request can no longer be used")
			return
		}
		h.log.Error("enrol request collect failed")
		ac.fail(websocket.StatusInternalError, "error", "unavailable")
		return
	}
	orgID := host.OrgID
	hostID := host.ID
	detail := map[string]any{"name": host.Name, "via": "approval", "user_code": r.UserCode}
	if r.DecidedBy != nil {
		detail["approved_by"] = r.DecidedBy.String()
	}
	ctx := ac.parent
	if reqHash, err := h.st.HostApprovalOf(ctx, r.ID); err == nil {
		// Approved with others in one request (api-v1 v1.104).
		ctx = audit.WithHostApproval(ctx, hex.EncodeToString(reqHash[:4]))
	} else if !errors.Is(err, store.ErrNotFound) {
		h.log.Error("host approval lookup failed")
	}
	h.aud.Record(ctx, store.AuditRow{
		Via:       audit.ViaAgent,
		OrgID:     &orgID,
		ProjectID: host.GrantProjectID(),
		HostID:    &hostID,
		Action:    audit.ActionHostEnroll,
		Decision:  audit.DecisionAllowed,
		Detail:    detail,
	})
	if len(host.Grants) > 1 {
		h.auditGrants(ctx, host, r.DecidedBy)
	}
	err = ac.writeThenClose(enrolledFrame{
		V:            1,
		Type:         "enrolled",
		HostID:       host.ID,
		CredentialID: credID,
		Credential:   plain,
	}, websocket.StatusNormalClosure, "")
	if err != nil {
		h.log.Error("enroll write failed")
	}
}

// auditGrants writes a host.access_grant row for each project a host joined
// with several of, since the host.enroll row names one at most (api-v1
// v1.146).
func (h *Hub) auditGrants(ctx context.Context, host store.Host, approvedBy *uuid.UUID) {
	for _, g := range host.Grants {
		detail := map[string]any{"project_id": g.ProjectID.String(), "level": g.Level, "via": "approval"}
		if p, err := h.st.GetProject(ctx, g.ProjectID); err == nil {
			detail["project_name"] = p.Name
		} else {
			h.log.Error("project lookup for an audit row failed")
		}
		if approvedBy != nil {
			detail["approved_by"] = approvedBy.String()
		}
		h.aud.Record(ctx, store.AuditRow{
			Via:       audit.ViaAgent,
			OrgID:     &host.OrgID,
			ProjectID: &g.ProjectID,
			HostID:    &host.ID,
			Action:    audit.ActionHostAccessGrant,
			Decision:  audit.DecisionAllowed,
			Detail:    detail,
		})
	}
}
