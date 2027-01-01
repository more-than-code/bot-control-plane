package api

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/guardrail"
)

// A follow-up is one turn that the person did not type: the assistant is told
// how a change they confirmed has ended (docs/spec-deploy-agent.md, D13). The
// page names only the action; every word the model gets is the server's own or
// is marked as data.

// assistantFollowUps is how many follow-ups may come one after another. Then
// the assistant waits for the person.
const assistantFollowUps = 3

var errAssistantFollows = errors.New("the person did not type this turn, so a card can only be for the same entry on the same host. Say what you suggest, and wait for their message")

// endedAction is the person's own action of this chat, once it has ended.
func (s *Server) endedAction(ctx context.Context, p principal, chat uuid.UUID, text string) (*store.AssistantAction, error) {
	id, err := uuid.Parse(text)
	if err != nil {
		return nil, store.ErrInvalid
	}
	a, err := s.Store.GetAssistantAction(ctx, p.User.ID, id)
	if err != nil {
		return nil, err
	}
	if a.ChatID != chat {
		return nil, store.ErrNotFound
	}
	if a = s.settledAction(ctx, a); a.State != store.ActionDone && a.State != store.ActionFailed {
		return nil, store.ErrConflict
	}
	return &a, nil
}

// asksAgain says whether the body asks the chat's last question again.
func (t *assistantTurn) asksAgain(last store.AssistantMessage, body assistantTurnBody) bool {
	if t.followUp != nil {
		return last.FollowUp != nil && *last.FollowUp == t.followUp.ID && (last.TurnID == t.id || body.Retry)
	}
	return last.TurnID == t.id || body.Retry && last.FollowUp == nil && last.Text == body.Text
}

// nothingToAdd is a follow-up that does not start: it was made before, too many
// came in a row, or the setting was turned off meanwhile.
func (t *assistantTurn) nothingToAdd() bool {
	if t.followUp == nil {
		return false
	}
	return !t.mayPrepare || t.inRow >= assistantFollowUps || t.followUp.FollowedUpAt != nil && t.replaces == uuid.Nil
}

// followUpResults is what an outcome means, in the program's words. None of
// them holds a name.
var followUpResults = map[string]string{
	outcomeSucceeded:    "It succeeded.",
	"unchanged":         "It succeeded. This version was running already.",
	"failed":            "It failed.",
	"rolled_back":       "It failed, and the host went back to the version before.",
	"rollback_failed":   "It failed, and going back to the version before failed too.",
	"image_unavailable": "It failed: the host could not get the image.",
	outcomeRefused:      "It was refused.",
	outcomeNotAllowed:   "It was refused: the person's role does not allow it.",
	outcomeChanged:      "It did not run: the entry is no longer as it was when the card was made.",
	outcomeBusy:         "It did not run: another change of the entry is running.",
	outcomeUnavailable:  "It did not run: the host is not connected.",
	outcomeUnknown:      "Nobody knows how it ended, because no answer came. Look at the entry's status.",
	outcomeError:        "It failed because of a fault in Deploybot.",
	outcomeApproved:     "Perhaps they left a part out, and its work may still be running or have failed. Look before you say what was done.",
	outcomeQueued:       "It waits for its turn. Look at list_databases for how it goes.",
}

var followUpKinds = map[string]string{
	changeDeploy: "deploy", changeRollback: "rollback", changeRestart: "restart", changeStop: "stop", changeRun: "run", changeVersion: "version change",
	changeCreate: "creation of the entry", changeEntry: "change of the entry's settings", changeCopy: "copy of an entry", changeDelete: "deletion of the entry",
	changeEnv: "change of the env set's settings", changeRoutes: "change of the web addresses", changeChecks: "change of the health checks",
	changeRemove: "removal of the container",
	changeSetup:  "setup", changeDatabaseSetup: "request about a database's backups", changeDatabaseRestore: "request to restore a backup",
	changeDatabaseMove: "request to move a database", changeVolumeCopy: "request to copy a volume", changeHostApproval: "request to approve servers",
	changeHostRemoval: "request to remove servers", changeBackup: "backup", changeTakeBack: "taking back of the request",
}

// followUpThings is what an action's entry is, where it is not an entry. Of
// servers it is only how many they were.
var followUpThings = map[string]string{
	changeEnv: "env_set", changeSetup: "projects", changeHostApproval: "servers", changeHostRemoval: "servers", changeTakeBack: "about",
	changeDatabaseSetup: "database", changeDatabaseRestore: "database", changeDatabaseMove: "database", changeBackup: "database",
}

// note is what the turn tells the model, or nil for a typed turn.
func (t *assistantTurn) note() *guardrail.FollowUp {
	a := t.followUp
	if a == nil {
		return nil
	}
	kind, result := followUpKinds[a.Kind], followUpResults[a.Outcome]
	if kind == "" {
		kind = "change"
	}
	if result == "" {
		result = followUpResults[outcomeError]
	}
	thing := cmp.Or(followUpThings[a.Kind], "entry")
	var about []string
	if id := actionProject(*a); id != nil {
		about = append(about, "project_id: "+id.String())
	}
	about = append(about, thing+": "+foreignText(a.Entry))
	if a.HostID != nil {
		about = append(about, "host_id: "+a.HostID.String(), "host: "+foreignText(a.HostName))
	}
	if a.Detail != "" {
		about = append(about, "reason: "+a.Detail)
	}
	did := "confirmed"
	if a.Outcome == outcomeApproved {
		did = "approved"
	}
	return &guardrail.FollowUp{Result: "The person " + did + " the " + kind + ". " + result, Text: strings.Join(about, "\n")}
}

// mayFollow keeps a card of a turn that nobody typed to the entry and the host
// of the change it follows, below the highest level. A change of settings names
// no host: a card after it can be for a host the entry was deployed to before.
// An env set may have the name of an entry, so nothing follows from one to the other.
func (t *assistantTurn) mayFollow(ctx context.Context, in assistantInput, change preparedChange) error {
	a := t.followUp
	if a == nil {
		return nil
	}
	project, _ := uuid.Parse(in.ProjectID)
	if project != a.ProjectID || change.entry != a.Entry || (change.kind == changeEnv) != (a.Kind == changeEnv) || change.level != levelOrdinary && change.level != levelInterrupts {
		return errAssistantFollows
	}
	if !change.onHost {
		return nil
	}
	if a.HostID != nil {
		if host, _ := uuid.Parse(in.HostID); host != *a.HostID {
			return errAssistantFollows
		}
		return nil
	}
	path, err := in.entryOnHost()
	if err != nil {
		return err
	}
	var before struct {
		Items []struct{} `json:"items"`
	}
	if err := t.read(ctx, routeEntry+"/deploys", path, url.Values{"host_id": {in.HostID}, "limit": {"1"}}, nil, &before); err != nil {
		return err
	}
	if len(before.Items) == 0 {
		return errAssistantFollows
	}
	return nil
}
