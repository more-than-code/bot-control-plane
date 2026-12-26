package audit

import "context"

// Setup requests (api-v1 v1.76). Detail never holds the request id, only
// the "request" reference (first 8 hex of the SHA-256 of the id). Each step
// an approval runs also writes its usual row (project.create,
// host.access.grant or .update, domain.assign, host.policy.apply) with
// "via": "setup_request" and the request reference in its detail.
const (
	ActionSetupRequestCreate  = "setup.request.create"
	ActionSetupRequestApprove = "setup.request.approve"
	ActionSetupRequestDecline = "setup.request.decline"
)

// ViaSetupRequest is the detail "via" of a row written by a step of an
// approved setup request.
const ViaSetupRequest = "setup_request"

// requestMark is the approved request whose step a context runs.
type requestMark struct{ via, ref string }

type requestMarkKey struct{}

// WithSetupRequest marks ctx as running a step of the setup request ref:
// Record adds "via": "setup_request" and "setup_request": ref to the detail
// of every row written with it.
func WithSetupRequest(ctx context.Context, ref string) context.Context {
	return context.WithValue(ctx, requestMarkKey{}, requestMark{ViaSetupRequest, ref})
}
