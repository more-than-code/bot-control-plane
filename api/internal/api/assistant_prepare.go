package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The tools that prepare a change (docs/spec-deploy-agent.md, step 2; those of
// step 3 are in assistant_setup.go). Each asks
// one route of the API for the plan an AI app would get and puts it on the
// person's screen as a card. None of them, and no other tool, can carry one out.

const cardOnScreen = "The card is on the person's screen. Nothing has changed."

// Kinds of a prepared change, the words the card knows.
const (
	changeDeploy   = "deploy"
	changeRollback = "rollback"
	changeRestart  = "restart"
	changeStop     = "stop"
	changeRun      = "run"
	changeVersion  = "version"
)

// Levels of a card.
const (
	levelOrdinary   = "ordinary"
	levelInterrupts = "interrupts" // a running service stops or changes back
)

var (
	errAssistantRole      = errors.New("this person's role does not allow this change")
	errAssistantOneCard   = errors.New("one card at a time: finish your answer, the card you prepared is on the screen")
	errAssistantChanges   = errors.New("this person has had the most changes the assistant prepares in a day: tell them where in the console to do it")
	errAssistantVersion   = errors.New("give a version (tag) of the entry's own image, from list_image_versions, or a digest")
	errAssistantSame      = errors.New("the entry already has this version: prepare a deploy to run it")
	errAssistantNoVersion = errors.New("that deploy kept no version to go back to: choose another one from deploy_history that succeeded")
	errAssistantProgram   = errors.New("this entry is a program, not an image: it can only be run, stopped or restarted")
)

const propVersion = `"version":{"type":"string","description":"A tag from list_image_versions, or a digest that starts with sha256:. Not an image name."}`

func assistantPrepares() []assistantToolSpec {
	onHost := objectSchema(`"project_id","entry","host_id"`, propProject, propEntry, propHost)
	const card = " It changes nothing: it shows the person a card, and only their press of Confirm carries it out. Write your answer first and call this last."
	return append([]assistantToolSpec{
		{"prepare_deploy", "Prepares a deploy of one catalog entry on one host, in the version its settings name." + card, onHost, act(changeDeploy, levelOrdinary)},
		{"prepare_rollback", "Prepares going back to the version of an earlier deploy that succeeded: deploy_id from deploy_history, of another version than the one that runs." + card,
			objectSchema(`"project_id","entry","host_id","deploy_id"`, propProject, propEntry, propHost, propDeploy), (*assistantTurn).prepareRollback},
		{"prepare_restart", "Prepares restarting one catalog entry on one host, in the version that runs." + card, onHost, act(changeRestart, levelOrdinary)},
		{"prepare_stop", "Prepares stopping one catalog entry on one host." + card, onHost, act(changeStop, levelInterrupts)},
		{"prepare_run", "Prepares running a job, or starting an entry that is stopped, on one host." + card, onHost, act(changeRun, levelOrdinary)},
		{"prepare_image_version", "Prepares changing which version (tag) of its image a catalog entry names. Nothing is deployed by it: when it is done, prepare a deploy." + card,
			objectSchema(`"project_id","entry","version"`, propProject, propEntry, propVersion), (*assistantTurn).prepareVersion},
	}, slices.Concat(assistantSetups(card), assistantRequests(card))...)
}

func isPrepareTool(name string) bool {
	return slices.ContainsFunc(assistantPrepares(), func(spec assistantToolSpec) bool { return spec.name == name })
}

// preparedChange is a change for prepare: the route that plans it, and what the card
// shows beside the project, the entry and the host.
type preparedChange struct {
	kind, level string
	pattern     string
	path        map[string]string // nil: the project and the entry
	entry       string            // what the card names, when it is not the input's entry
	onHost      bool              // it is about the input's host
	body        map[string]any
	changes     []assistantField
	// check looks at the plan before a card is made of it.
	check func(context.Context, *planSink) error
	// rows reads changes from the plan instead.
	rows planRows
}

// act is a tool about one entry on one host whose route takes nothing else.
func act(kind, level string) func(*assistantTurn, context.Context, assistantInput) (any, error) {
	return func(t *assistantTurn, ctx context.Context, in assistantInput) (any, error) {
		change := preparedChange{kind: kind, level: level, pattern: "POST /v1/projects/{id}/catalog/{name}/" + kind,
			onHost: true, body: map[string]any{"host_id": in.HostID}}
		if kind == changeDeploy {
			entry, err := t.imageEntry(ctx, in)
			if err != nil {
				return nil, err
			}
			change.changes = []assistantField{{Field: "image", To: entry.image}}
		}
		return t.prepare(ctx, in, change)
	}
}

func (t *assistantTurn) prepareRollback(ctx context.Context, in assistantInput) (any, error) {
	path, err := in.entryOnHost()
	if err != nil {
		return nil, err
	}
	if !uuidIn(in.DeployID) {
		return nil, errAssistantInput
	}
	path["deploy_id"] = in.DeployID
	var got struct {
		Deploy struct {
			Digest string `json:"digest"`
		} `json:"deploy"`
	}
	if err := t.read(ctx, routeEntry+"/deploys/{deploy_id}", path, url.Values{"host_id": {in.HostID}}, nil, &got); err != nil {
		return nil, err
	}
	if !catalog.ValidDigest(got.Deploy.Digest) {
		return nil, errAssistantNoVersion
	}
	return t.prepare(ctx, in, preparedChange{
		kind: changeRollback, level: levelInterrupts, pattern: "POST /v1/projects/{id}/catalog/{name}/rollback",
		onHost:  true,
		body:    map[string]any{"digest": got.Deploy.Digest, "host_id": in.HostID},
		changes: []assistantField{{Field: "version", To: got.Deploy.Digest}},
	})
}

// imageEntryView is an image entry's settings as the API answers them.
type imageEntryView struct {
	image string
	spec  map[string]json.RawMessage
}

func (t *assistantTurn) imageEntry(ctx context.Context, in assistantInput) (imageEntryView, error) {
	if !uuidIn(in.ProjectID) || in.Entry == "" {
		return imageEntryView{}, errAssistantInput
	}
	var got struct {
		Kind string                     `json:"kind"`
		Spec map[string]json.RawMessage `json:"spec"`
	}
	if err := t.read(ctx, routeEntry, map[string]string{"id": in.ProjectID, "name": in.Entry}, nil, nil, &got); err != nil {
		return imageEntryView{}, err
	}
	if got.Kind != "image" {
		return imageEntryView{}, errAssistantProgram
	}
	out := imageEntryView{spec: got.Spec}
	if json.Unmarshal(got.Spec["image"], &out.image) != nil {
		return imageEntryView{}, errAssistantRead
	}
	return out, nil
}

// prepareVersion changes the tag or the digest of an entry's image and nothing
// else (D4). The repository stays the entry's own: the server puts the new
// reference together.
func (t *assistantTurn) prepareVersion(ctx context.Context, in assistantInput) (any, error) {
	entry, err := t.imageEntry(ctx, in)
	if err != nil {
		return nil, err
	}
	ref, err := catalog.ParseImageRef(entry.image)
	if err != nil {
		return nil, errAssistantRead
	}
	image := ref.Host + "/" + ref.Path
	switch {
	case catalog.ValidDigest(in.Version):
		image += "@" + in.Version
	case catalog.ValidTag(in.Version):
		image += ":" + in.Version
	default:
		return nil, errAssistantVersion
	}
	if image == ref.Image {
		return nil, errAssistantSame
	}
	stored := entry.spec["image"]
	if entry.spec["image"], err = json.Marshal(image); err != nil {
		return nil, errAssistantRead
	}
	return t.prepare(ctx, in, preparedChange{
		kind: changeVersion, level: levelOrdinary, pattern: "PUT /v1/projects/{id}/catalog/{name}",
		body:    map[string]any{"kind": "image", "spec": entry.spec},
		changes: []assistantField{{Field: "image", From: entry.image, To: image}},
		check: func(ctx context.Context, plan *planSink) error {
			// The plan holds the whole entry, which the card does not show. With the
			// old image put back it has to be the entry as it is stored.
			c, err := t.s.Store.GetCatalogWriteConfirmation(ctx, plan.hash)
			if err != nil {
				return errAssistantRead
			}
			now, err := t.s.Store.GetCatalogEntry(ctx, c.ProjectID, c.EntryName)
			if err != nil {
				return errAssistantRead
			}
			var planned map[string]json.RawMessage
			if json.Unmarshal(c.Body, &planned) != nil {
				return errAssistantRead
			}
			planned["image"] = stored
			if now.SpecHash != c.BaseSpecHash || !sameJSON(planned, now.ImageRaw) {
				t.s.logger().Error("an assistant's version change would change more than the version")
				return errAssistantRead
			}
			return nil
		},
	})
}

// sameJSON says whether a and b are the same JSON value.
func sameJSON(a, b any) bool {
	var out [2][]byte
	for i, v := range []any{a, b} {
		raw, err := json.Marshal(v)
		if err != nil {
			return false
		}
		var plain any
		if json.Unmarshal(raw, &plain) != nil {
			return false
		}
		out[i], _ = json.Marshal(plain) // sorts the keys
	}
	return bytes.Equal(out[0], out[1])
}

// prepare plans one change as the assistant and keeps it as the chat's waiting
// action. The key of the plan stays in planAnswer.
func (t *assistantTurn) prepare(ctx context.Context, in assistantInput, change preparedChange) (any, error) {
	older, err := t.mayCard(ctx)
	if err != nil {
		return nil, err
	}
	if change.entry == "" {
		change.entry = in.Entry
	}
	if change.path == nil {
		change.path = map[string]string{"id": in.ProjectID, "name": in.Entry}
	}
	if err := t.mayFollow(ctx, in, change); err != nil {
		return nil, err
	}
	if err := t.s.limitAssistantActions(ctx, t.p.User.ID); err != nil {
		return nil, err
	}
	a := store.AssistantAction{
		ID: uuid.New(), UserID: t.p.User.ID, ChatID: t.chat, Kind: change.kind, Level: change.level, Entry: change.entry,
		IdempotencyKey: uuid.NewString(), State: store.ActionWaiting,
	}
	project, err := t.thing(ctx, "/projects/{id}", in.ProjectID)
	if err != nil {
		return nil, err
	}
	a.ProjectID, a.ProjectName = uuid.MustParse(in.ProjectID), project.Name
	body := map[string]any{"idempotency_key": a.IdempotencyKey}
	for k, v := range change.body {
		body[k] = v
	}
	if change.onHost {
		host, err := t.thing(ctx, "/hosts/{id}", in.HostID)
		if err != nil {
			return nil, err
		}
		id := uuid.MustParse(in.HostID)
		a.HostID, a.HostName = &id, host.Name
	}
	plan := &planSink{}
	env, status, err := t.dispatch(context.WithValue(ctx, planSinkKey{}, plan), a.ID.String(), change.pattern, change.path, nil, body)
	if err != nil {
		return nil, err
	}
	if env.Code != "ok" {
		return nil, refusedPlan(env)
	}
	if status != http.StatusAccepted || plan.hash == nil {
		// A plan route that did something else than plan. It has no way to.
		t.s.logger().Error("a route answered the assistant without a plan")
		return nil, errAssistantRead
	}
	if change.check != nil {
		if err := change.check(ctx, plan); err != nil {
			return nil, err
		}
	}
	if change.rows != nil {
		rows, level, err := change.rows(ctx, plan)
		if err == nil {
			change.changes, err = cardRows(rows)
		}
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 && change.kind != changeDelete { // a delete is a change without a row too
			return nil, errAssistantNothing
		}
		a.Level = level
	}
	a.PlanTable, a.PlanHash, a.Plan = plan.table, plan.hash, cleanText(plan.plan)
	a.CreatedAt, a.ExpiresAt = t.s.now().UTC(), plan.expires
	if a.Changes, err = json.Marshal(nonNilSlice(change.changes)); err != nil {
		return nil, errAssistantRead
	}
	ctx = context.WithoutCancel(ctx) // a stopped turn must not end the older card alone
	if err := t.replace(ctx, a.ID, older); err != nil {
		return nil, err
	}
	return t.keep(ctx, a)
}

// refusedPlan is why the API made no plan, for the model. The reason names
// things of the person's own project, and is data.
func refusedPlan(env answer) error {
	switch env.Code {
	case "not_found":
		return errAssistantMissing
	case "forbidden":
		if env.Msg == "forbidden" {
			return errAssistantRole
		}
	case "error":
		return errAssistantRead
	}
	return errors.New("Deploybot would refuse this change, so there is no card. Its reason: " + foreignText(env.Msg))
}

// actionNote stands for a card in a stored answer. A later turn reads what
// became of it in its place (actionNotes).
func actionNote(id uuid.UUID) string { return "[Card " + id.String() + "]" }

var actionNoteForm = regexp.MustCompile(`\[Card ([0-9a-f-]{36})\]`)

// noteName is a name inside a note. Without square brackets it cannot end the
// note and begin another.
func noteName(name string) string {
	return strings.NewReplacer("[", "(", "]", ")").Replace(foreignText(name))
}

// actionNotes is an answer for the model, with each card's note saying in the
// program's words what became of it.
func (s *Server) actionNotes(text string, actions map[uuid.UUID]store.AssistantAction) string {
	return actionNoteForm.ReplaceAllStringFunc(text, func(note string) string {
		id, _ := uuid.Parse(actionNoteForm.FindStringSubmatch(note)[1])
		a, ok := actions[id]
		if !ok {
			return "[A card was shown]"
		}
		what := a.Kind + " of " + noteName(a.Entry)
		if a.Kind == changeHostApproval || a.Kind == changeHostRemoval {
			what += " servers"
		}
		if a.HostName != "" {
			what += " on " + noteName(a.HostName)
		}
		if a.Detail != "" && (a.State == store.ActionCancelled || a.State == store.ActionWithdrawn) {
			return "[A card was shown: " + what + ". Its request was taken back. " + noteName(a.Detail) + "]"
		}
		if a.State == store.ActionWithdrawn && a.Outcome == outcomeUnknown {
			return "[A card was shown: " + what + ". It ended, and nobody knows how.]"
		}
		if a.Outcome == outcomeApproved {
			return "[A card was shown: " + what + ". The person approved it on its page. " + followUpResults[outcomeApproved] + "]"
		}
		return "[A card was shown: " + what + ". " + map[string]string{
			store.ActionWaiting:   "The person has not decided. Nothing has changed.",
			store.ActionOpen:      "It waits for the person's answer on its page. Nothing has changed.",
			store.ActionRunning:   "The person confirmed it. It is still running.",
			store.ActionDone:      "The person confirmed it. It ended: " + a.Outcome + ".",
			store.ActionFailed:    "The person confirmed it. It did not succeed: " + a.Outcome + ".",
			store.ActionCancelled: "The person cancelled it. Nothing has changed.",
			store.ActionWithdrawn: "It was replaced or taken back. Nothing has changed.",
			actionExpired:         "It ended before the person decided. Nothing has changed.",
		}[s.actionState(a)] + "]"
	})
}
