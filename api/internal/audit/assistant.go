package audit

import "context"

// The console's assistant (api-v1 v1.124, docs/spec-deploy-agent.md, D14).

type assistantMark struct{ chat, action string }

type assistantKey struct{}

// ByAssistant says whether ctx carries the mark of WithAssistant.
func ByAssistant(ctx context.Context) bool { return ctx.Value(assistantKey{}) != nil }

// Via is ViaAssistant for work marked with WithAssistant, else otherwise.
func Via(ctx context.Context, otherwise string) string {
	if ByAssistant(ctx) {
		return ViaAssistant
	}
	return otherwise
}

// WithAssistant marks ctx as the assistant's work in a chat: every row recorded
// with it has via "assistant" and names the chat and, once a change is prepared,
// its action. Without it a refusal would blame the person's own AI app.
func WithAssistant(ctx context.Context, chat, action string) context.Context {
	return context.WithValue(ctx, assistantKey{}, assistantMark{chat, action})
}

// PlanVia is who made a plan as its table keeps it: the assistant, or an AI app.
func PlanVia(via string) string {
	if via == ViaAssistant {
		return ViaAssistant
	}
	return ViaMCP
}
