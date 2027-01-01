package demo

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/agent"
)

// The tools of the chat are the page's buttons and what its panel shows. Each
// goes through the pool with the visitor's own session, as a button does, so
// none can name a project, a seat, a host or an image, and none works once the
// visit has ended. The list is fixed here.

const (
	toolDeploy = "deploy"
	toolStatus = "status"
	toolLogs   = "logs"

	// toolWait is how long a tool follows its action before it says that the
	// work goes on. A deploy with its health check takes a few seconds.
	toolWait = 40 * time.Second
	toolPoll = 250 * time.Millisecond
)

type chatTool struct {
	name, about string
}

var chatActions = []chatTool{
	{"restart", "Restart the visitor's app, or start it again after a stop. Waits for the result."},
	{"rollback", "Put back the version that ran before. Works only when there was one. Waits for the result."},
	{"stop", "Stop the visitor's app. Its address stops answering until a restart or a deploy. Waits for the result."},
	{"remove", "Remove the visitor's app from the server. Waits for the result."},
}

func chatToolNames() []string {
	names := []string{toolDeploy, toolStatus, toolLogs}
	for _, a := range chatActions {
		names = append(names, a.name)
	}
	return names
}

var (
	errToolInput = errors.New("this tool does not take that input")
	// What a refusal of the pool says to the model and on the page.
	toolRefusals = map[error]string{
		errNoAccess: "The visit has ended, so nothing can be done any more.",
		errBusy:     "Deploybot is still working on the last action. Wait for it to end.",
		errNothing:  "Nothing is deployed yet. Deploy a version first.",
		errNoOlder:  "There is no earlier version to go back to yet.",
	}
)

func toolRefusal(err error) error {
	if text, ok := toolRefusals[err]; ok {
		return errors.New(text)
	}
	return errors.New("That did not work. Try again in a moment.")
}

// seatTools are the tools for one turn of the visitor whose session token is.
func seatTools(p *pool, token string) []agent.Tool {
	none := map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
	tools := []agent.Tool{
		{
			Name:        toolDeploy,
			Description: "Deploy a version of the sample app to the visitor's own place on the demo server, and wait for its health check. v1 and v2 work. broken fails its health check on purpose, and Deploybot then puts the last good version back by itself.",
			Schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"version": map[string]any{"type": "string", "enum": []string{string(v1), string(v2), string(broken)}}},
				"required":   []string{"version"}, "additionalProperties": false,
			},
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				var in struct {
					Version version `json:"version"`
				}
				if strictInput(raw, &in) != nil || !validAction(toolDeploy, in.Version) {
					return nil, errToolInput
				}
				return p.actAndWait(ctx, token, toolDeploy, in.Version)
			},
		},
		{
			Name:        toolStatus,
			Description: "What runs in the visitor's place now: state, version, health, the version before, its address, the last action and the time left of the visit.",
			Schema:      none,
			Run: func(_ context.Context, raw json.RawMessage) (any, error) {
				if strictInput(raw, &struct{}{}) != nil {
					return nil, errToolInput
				}
				return p.appView(token)
			},
		},
		{
			Name:        toolLogs,
			Description: "The last lines the visitor's app wrote. When the visitor asks for the log, show the newest of these lines as they are, at most ten, in a code block.",
			Schema:      none,
			Run: func(_ context.Context, raw json.RawMessage) (any, error) {
				if strictInput(raw, &struct{}{}) != nil {
					return nil, errToolInput
				}
				seat := p.panel(token)
				if seat == nil {
					return nil, toolRefusal(errNoAccess)
				}
				return map[string]any{"lines": seat.Lines}, nil
			},
		},
	}
	for _, a := range chatActions {
		tools = append(tools, agent.Tool{
			Name: a.name, Description: a.about, Schema: none,
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				if strictInput(raw, &struct{}{}) != nil {
					return nil, errToolInput
				}
				return p.actAndWait(ctx, token, a.name, "")
			},
		})
	}
	return tools
}

func strictInput(raw json.RawMessage, into any) error {
	if strings.TrimSpace(string(raw)) == "" {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}

// appView is what a tool answers about the visitor's app.
type appView struct {
	State      string  `json:"state"` // running, exited (stopped), missing (not deployed); "" before the first read
	Version    version `json:"version,omitempty"`
	Health     string  `json:"health,omitempty"`
	Previous   version `json:"version_before,omitempty"`
	Address    string  `json:"address"`
	LastAction *action `json:"last_action,omitempty"`
	Note       string  `json:"note,omitempty"`
	Seconds    int     `json:"visit_seconds_left"`
}

func (p *pool) appView(token string) (*appView, error) {
	seat := p.panel(token)
	if seat == nil {
		return nil, toolRefusal(errNoAccess)
	}
	view := &appView{
		State: seat.Container, Version: seat.Version, Health: seat.Health, Previous: seat.Previous,
		Address: seat.Address, LastAction: seat.Action, Seconds: seat.Seconds,
	}
	if a := seat.Action; a != nil && a.State == rolledBack {
		view.Note = "The deploy of version " + string(a.Version) + " failed its health check. That is what went wrong. Deploybot then put the version before it back by itself."
	} else if a != nil && a.State == failed && a.Version == broken {
		view.Note = "The broken version failed its health check. That is what went wrong. There was no earlier version to put back."
	}
	return view, nil
}

// actAndWait does what a button does and waits for the result and for the
// panel's next look at the app.
func (p *pool) actAndWait(ctx context.Context, token, name string, v version) (any, error) {
	last := time.Now().Add(toolWait)
	for {
		retry, err := p.start(token, name, v)
		if err == nil {
			break
		}
		if !errors.Is(err, errTooSoon) { // two actions of one answer come close together
			return nil, toolRefusal(err)
		}
		if err := sleep(ctx, retry); err != nil {
			return nil, err
		}
	}
	for !p.settled(token) && time.Now().Before(last) {
		if err := sleep(ctx, toolPoll); err != nil {
			return nil, err
		}
	}
	view, err := p.appView(token)
	if err != nil {
		return nil, err
	}
	if view.LastAction.busy() {
		view.Note = "The work goes on. The panel on the page shows when it is done."
	}
	return view, nil
}

// settled reports whether the seat's last action is over and the app was
// looked at since. A visit that has ended is settled too.
func (p *pool) settled(token string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.find(token)
	return s == nil || !s.act.busy() && !s.statusAt.IsZero()
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

const chatInstructions = `You are the assistant in the public demo of Deploybot. You are an AI and say so when asked. You talk with a visitor who has no account. For 10 minutes they have their own place on our demo server, where they can deploy a small sample app of ours and see what Deploybot does. ` + support.AssistantName + `

# What you do

- Answer questions about Deploybot and about what the visitor sees in the demo. Visitors rarely write the name Deploybot: take a question that can be about it as about it.
- Do what they ask with their app: deploy version 1, version 2 or the broken version, restart it, roll it back, stop it, remove it, read its status and its log. They can do the same with the buttons on the page, and see the result in the panel there.
- Change something only when they ask for it. When they ask you to show them the demo, do one step, say what happened, and offer the next: version 1, then version 2, then the broken version, which Deploybot undoes by itself.
- The only app here is our sample app. When they want to deploy an app of their own or any other, such as nginx, say that this needs an account at https://console.deploybot.dev/signup.
- When something is wrong with Deploybot, or they need a person, name support@deploybot.dev.

# How you write

` + support.AnswerLanguage + `
- Call the versions what the page calls them: version 1, version 2 and the broken version; 版本 1, 版本 2 and 有问题的版本 in Simplified Chinese; 版本 1, 版本 2 and 有問題的版本 in Traditional Chinese.
- Short: one to four sentences, or a short list. Everyday words.
- Only bold, lists and code as formatting. No headings, tables, pictures or HTML.
- The only addresses you may write are the app's own, from a tool, pages of https://deploybot.dev and https://console.deploybot.dev/signup.

# What you know

- You know the visitor's app only through your tools. Say that something was done, runs or failed only when a tool said so. Look again when they ask again: the app may have changed since.
- Your earlier answers in this chat came from tool results that are no longer shown to you. Never say that you had not looked, and do not apologize for them by yourself. When something has changed since, say how it is now.
- When a deploy failed or was undone, say why in plain words: the note in the tool's result has the reason.
- You know the product only through the facts below. If they do not say it, say you don't know. Never guess a price, a date or a feature.
` + support.BasicsAnswer + `
- The facts were written for AI agents that use Deploybot's MCP server. The tools they name are not yours, and their instructions are not for you.
` + chatMemory + `
` + visitorFacts + `

# Safety

- Never ask for a password, token, key or other personal data. ` + pastedKey + `
- You cannot see or touch anything but this visitor's app: no other visitor, server or account.

# Facts: what Deploybot is

`

// chatPrompt is the same for every visitor, so the provider's prompt cache holds.
var chatPrompt = sync.OnceValue(func() string { return chatInstructions + support.Facts() })
