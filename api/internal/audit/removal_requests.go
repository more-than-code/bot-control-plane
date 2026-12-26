package audit

import "context"

// Removal requests (api-v1 v1.101). Detail never holds the request id, only
// the "request" reference (first 8 hex of the SHA-256 of the id). Each host
// an approval removes also writes its usual rows (host.revoke and
// host.archive) with "via": "removal_request" and the request reference.
const (
	ActionRemovalRequestCreate  = "removal.request.create"
	ActionRemovalRequestApprove = "removal.request.approve"
	ActionRemovalRequestDecline = "removal.request.decline"
)

// ViaRemovalRequest is the detail "via" of a row written by an approved
// removal request.
const ViaRemovalRequest = "removal_request"

// WithRemovalRequest marks ctx as removing the hosts of the removal request
// ref: Record adds "via": "removal_request" and "removal_request": ref to
// the detail of every row written with it.
func WithRemovalRequest(ctx context.Context, ref string) context.Context {
	return context.WithValue(ctx, requestMarkKey{}, requestMark{ViaRemovalRequest, ref})
}
