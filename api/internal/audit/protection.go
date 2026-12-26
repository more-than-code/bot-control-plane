package audit

import (
	"context"
	"sync/atomic"
)

// Protected projects (api-v1 v1.103, docs/spec-protected-projects.md).
const (
	ActionProjectProtect   = "project.protect"
	ActionProjectUnprotect = "project.unprotect"
	// The request, the person's answer, and the end of an unlock before its
	// 30 minutes. Detail "unlock" names the request in each.
	ActionUnlockRequest = "project.unlock_request"
	ActionUnlockApprove = "project.unlock"
	ActionUnlockDecline = "project.unlock_decline"
	ActionUnlockEnd     = "project.lock"
	// ActionMemberPasskeyAdded and ActionMemberPasskeyRemoval tell a protected
	// project's owners about the passkeys of someone who can change it.
	ActionMemberPasskeyAdded   = "project.member_passkey_added"
	ActionMemberPasskeyRemoval = "project.member_passkey_removal"

	// ViaHost is the detail "via" of a change made with
	// `deploybot-server unprotect` on the server's own host.
	ViaHost = "host"
)

type unlockKey struct{}

// WithUnlockNote lets SetUnlock name, later in the same request, the unlock
// an agent's change runs under. Every row recorded with ctx then carries it.
func WithUnlockNote(ctx context.Context) context.Context {
	return context.WithValue(ctx, unlockKey{}, new(atomic.Pointer[string]))
}

// SetUnlock names the unlock; ref is a request reference, never its id.
func SetUnlock(ctx context.Context, ref string) {
	if note, ok := ctx.Value(unlockKey{}).(*atomic.Pointer[string]); ok {
		note.Store(&ref)
	}
}

func unlockRef(ctx context.Context) string {
	if note, ok := ctx.Value(unlockKey{}).(*atomic.Pointer[string]); ok {
		if ref := note.Load(); ref != nil {
			return *ref
		}
	}
	return ""
}
