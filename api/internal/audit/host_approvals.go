package audit

import "context"

// Host approval requests (api-v1 v1.104). Detail never holds the request
// id, only the "request" reference (first 8 hex of the SHA-256 of the id).
// Each machine an approval lets in also writes its usual rows
// (host.enroll_request.approve and host.enroll) with
// "via": "host_approval_request" and the request reference.
const (
	ActionHostApprovalCreate  = "host_approval.request.create"
	ActionHostApprovalApprove = "host_approval.request.approve"
	ActionHostApprovalDecline = "host_approval.request.decline"
)

// ViaHostApproval is the detail "via" of a row written by an approved host
// approval request.
const ViaHostApproval = "host_approval_request"

// WithHostApproval marks ctx as approving the machines of the host approval
// request ref: Record adds "via": "host_approval_request" and
// "host_approval_request": ref to the detail of every row written with it.
func WithHostApproval(ctx context.Context, ref string) context.Context {
	return context.WithValue(ctx, requestMarkKey{}, requestMark{ViaHostApproval, ref})
}
