package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Copies of an entry's volume to another host (api-v1 v1.141,
// docs/spec-volume-copy.md): the agent may propose one; the person who asked
// approves it on a page of its own.

const requestVolumeCopySchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "entry", "volume", "from_host_id", "to_host_id", "mode"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
    "entry": {"type": "string", "description": "The catalog entry whose files are copied."},
    "volume": {"type": "string", "description": "The name of the volume in that entry (get_catalog_entry, image.volumes)."},
    "to_volume": {"type": "string", "description": "The volume to fill on the new host, when it must have another name."},
    "from_host_id": {"type": "string", "format": "uuid", "description": "The host that has the files now, by its id in list_hosts."},
    "to_host_id": {"type": "string", "format": "uuid", "description": "The host that gets them. The project must be allowed to deploy there."},
    "mode": {"type": "string", "enum": ["rehearsal", "final"], "description": "rehearsal copies while every app keeps running, compares, and removes the copy again. final stops the apps that use the volume first, and they stay stopped after a good copy."},
    "reason": {"type": "string", "maxLength": 200, "description": "Optional short note shown to the person on the approval page, as plain text. At most 200 characters, no line breaks."}
  }
}`

const getVolumeCopyRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "description": "The request_id from request_volume_copy."}
  }
}`

// volumeCopyRule starts the description and the answer.
const volumeCopyRule = "This proposes the copy; only the person can approve it, on that page, with their passkey."

func registerVolumeCopies(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "request_volume_copy",
		Title: "Request a copy of an app's files",
		Description: volumeCopyRule + " Propose to copy the files of an app (one volume of a catalog entry) from one host to another, for example to move the app to a new server, and ask the signed-in person to approve it with one link, valid until expires_at. " +
			"The hosts connect directly, so nobody needs SSH, scp or a bucket. " +
			"Start with mode rehearsal for a large volume: it shows how long the copy takes, stops nothing and leaves nothing behind. " +
			"Mode final stops every app that uses the volume on the old host, copies it and compares every file. After a good copy those apps stay stopped and the old files stay; after a failed one the apps start again. " +
			"The volume on the new host must be empty: do not deploy the entry there first. One of the two hosts needs the web proxy (the edge) with a hostname of the project. " +
			"For a Postgres database use request_database_move instead. " +
			"The person must be owner or admin of the project. " +
			"The result has the link alone on its first line, then request_id and expires_at; post the link to the person. " + severalLinks + " " +
			"Asking again for the same volume of the entry replaces your earlier link. Follow the copy with get_volume_copy_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestVolumeCopySchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return requestVolumeCopy(ctx, api, raw)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_volume_copy_request",
		Title: "Get a request to copy an app's files",
		Description: "Read a request you made with request_volume_copy: state (pending, approved, declined, withdrawn or expired) and, once it is approved, copy: its state and step, how much was read and written, the apps it stopped, and why it waits or failed. " +
			"After a good final copy it says what to do next. " +
			"Only the person who asked can read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getVolumeCopyRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if !confirmationIDPattern.MatchString(in.RequestID) {
			return badRequest(errors.New("request_id must be the 43-character id from request_volume_copy"))
		}
		payload, fail := get(ctx, api, idPath("v1", "volume-copy-requests", in.RequestID), nil)
		if fail != nil {
			return fail
		}
		return presentVolumeCopyRequest(payload)
	})
}

// volumeCopyAsk is what is copied: the call's arguments and the request's fields.
type volumeCopyAsk struct {
	Entry      string `json:"entry"`
	Volume     string `json:"volume"`
	ToVolume   string `json:"to_volume,omitempty"`
	FromHostID string `json:"from_host_id"`
	ToHostID   string `json:"to_host_id"`
	Mode       string `json:"mode"`
}

func (a volumeCopyAsk) check() error {
	for _, f := range []struct{ name, value string }{{"entry", a.Entry}, {"volume", a.Volume}, {"to_volume", a.ToVolume}} {
		if !entryNamePattern.MatchString(f.value) && (f.name != "to_volume" || f.value != "") {
			return fmt.Errorf("%s must be a name of lowercase letters, digits and dashes", f.name)
		}
	}
	if err := requireUUID("from_host_id", a.FromHostID); err != nil {
		return err
	}
	if err := requireUUID("to_host_id", a.ToHostID); err != nil {
		return err
	}
	if a.Mode != "rehearsal" && a.Mode != "final" {
		return errors.New("mode must be rehearsal or final")
	}
	return nil
}

func requestVolumeCopy(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		ProjectID string `json:"project_id"`
		volumeCopyAsk
		Reason string `json:"reason"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := requireUUID("project_id", in.ProjectID); err != nil {
		return badRequest(err)
	}
	if err := in.check(); err != nil {
		return badRequest(err)
	}
	if in.Reason != "" && !reasonOK(in.Reason) {
		return badRequest(errors.New("reason must be at most 200 characters of plain text"))
	}
	payload, fail := post(ctx, api, idPath("v1", "projects", in.ProjectID, "volume-copy-requests"), struct {
		volumeCopyAsk
		Reason string `json:"reason,omitempty"`
	}{in.volumeCopyAsk, in.Reason})
	if fail != nil {
		return fail
	}
	var created createdRequest
	if json.Unmarshal(payload, &created) != nil || !confirmationIDPattern.MatchString(created.RequestID) || !pageURLOK(created.URL, "/copy-volume/", created.RequestID) {
		return toolError("error", errStatusShape.Error())
	}
	out, err := json.Marshal(map[string]any{
		"request_id": created.RequestID, "url": created.URL, "expires_at": publicString(created.ExpiresAt),
	})
	if err != nil {
		return toolError("error", "internal error")
	}
	stops := "Nothing stops."
	if in.Mode == "final" {
		stops = "Approving it stops the apps that the page names."
	}
	return present(out, fmt.Sprintf("%s\n%s Request %s for a %s copy of volume %s of %s is pending until %s. %s "+
		"Show the person this link and ask them to open it in their browser, signed in to Deploybot as themselves, check the two hosts and the apps, and confirm with their passkey.\n"+
		"Check the outcome with get_volume_copy_request."+takeBackHint,
		created.URL, volumeCopyRule, created.RequestID, in.Mode, in.Volume, in.Entry, summaryField(created.ExpiresAt), stops))
}

type volumeCopyCounts struct {
	Items   int64 `json:"items"`
	Files   int64 `json:"files"`
	Bytes   int64 `json:"bytes"`
	Skipped int64 `json:"skipped"`
	NotKept int64 `json:"not_kept"`
	Changed int64 `json:"changed"`
}

type volumeCopyApp struct {
	Name     string `json:"name"`
	HostName string `json:"host_name"`
	State    string `json:"state"`
}

// volumeCopyState is an allowlist of an approved copy.
type volumeCopyState struct {
	State      string           `json:"state"`
	Step       string           `json:"step"`
	Wait       *databaseNote    `json:"wait"`
	Reason     *databaseNote    `json:"reason"`
	CreatedAt  string           `json:"created_at"`
	FinishedAt *string          `json:"finished_at"`
	Read       volumeCopyCounts `json:"read"`
	Written    volumeCopyCounts `json:"written"`
	Services   []volumeCopyApp  `json:"services"`
	NewVolume  string           `json:"new_volume"`
	Tidying    bool             `json:"tidying"`
}

// volumeCopySteps says what a copy does in each step.
var volumeCopySteps = map[string]string{"check": "checking the connection and the free space", "stop": "checking once more before the copy", "copy": "copying and comparing"}

func (v *volumeCopyState) clean() bool {
	if !databaseRunStates[v.State] || volumeCopySteps[v.Step] == "" {
		return false
	}
	v.Wait.clean()
	v.Reason.clean()
	v.CreatedAt, v.NewVolume = publicString(v.CreatedAt), publicString(v.NewVolume)
	if v.FinishedAt != nil {
		at := publicString(*v.FinishedAt)
		v.FinishedAt = &at
	}
	for i, s := range v.Services {
		v.Services[i] = volumeCopyApp{publicString(s.Name), publicString(s.HostName), publicString(s.State)}
	}
	return true
}

// text says how an approved copy stands and what to do next.
func (v *volumeCopyState) text(ask volumeCopyAsk) string {
	if v == nil {
		return " Its copy is no longer recorded."
	}
	var out string
	switch {
	case v.State == "queued" || v.State == "running":
		out = " It is " + volumeCopySteps[v.Step]
		if v.State == "queued" {
			out = " It waits to start"
			if v.Wait != nil {
				out += ": " + summaryField(v.Wait.Msg)
			}
		} else if v.Step == "copy" {
			out += fmt.Sprintf(" (%d files read, %d written)", v.Read.Files, v.Written.Files)
		}
		return out + ". Ask again in about a minute."
	case v.State == "failed":
		out = " The copy failed"
		if v.Reason != nil {
			out += ": " + summaryField(v.Reason.Msg)
		}
		out += ". The files on the old host were not changed."
	case ask.Mode == "rehearsal":
		out = fmt.Sprintf(" The rehearsal worked: %d files, %d bytes. Its copy on the new host is removed again. Next: request_volume_copy with mode final.", v.Written.Files, v.Written.Bytes)
	default:
		out = fmt.Sprintf(" The files are on the new host, and every one is the same as on the old one: %d files, %d bytes.", v.Written.Files, v.Written.Bytes)
		if ask.ToVolume != "" && ask.ToVolume != ask.Volume {
			out += " Change the entry to use volume " + summaryField(ask.ToVolume) + " with update_catalog_entry."
		}
		out += " Now deploy the entry on the new host with deploy_entry, point its hostname there with set_routes, and check it with entry_status. The app on the old host stays stopped and keeps its files, so run_entry there goes back, as long as nothing new was written on the new host."
	}
	for _, s := range v.Services {
		switch s.State {
		case "stopped":
			if v.State == "failed" {
				out += " " + summaryField(s.Name) + " on " + summaryField(s.HostName) + " is being started again."
			}
		case "not_started":
			out += " " + summaryField(s.Name) + " on " + summaryField(s.HostName) + " could not be started again: check it with entry_logs and run_entry."
		}
	}
	if v.Tidying {
		out += " Deploybot is still tidying up; until that ends nothing can start on the new volume. Ask again in about a minute."
	}
	return out
}

func presentVolumeCopyRequest(payload json.RawMessage) *mcp.CallToolResult {
	var body struct {
		RequestID string `json:"request_id"`
		State     string `json:"state"`
		ProjectID string `json:"project_id"`
		volumeCopyAsk
		CreatedAt string           `json:"created_at"`
		ExpiresAt string           `json:"expires_at"`
		DoneAt    *string          `json:"done_at"`
		Copy      *volumeCopyState `json:"copy"`
	}
	if json.Unmarshal(payload, &body) != nil || !copyStates[body.State] || !uuidPattern.MatchString(body.ProjectID) || body.check() != nil ||
		body.Copy != nil && !body.Copy.clean() {
		return toolError("error", errStatusShape.Error())
	}
	body.RequestID, body.CreatedAt, body.ExpiresAt = publicString(body.RequestID), publicString(body.CreatedAt), publicString(body.ExpiresAt)
	if body.DoneAt != nil {
		at := publicString(*body.DoneAt)
		body.DoneAt = &at
	}
	out, err := json.Marshal(body)
	if err != nil {
		return toolError("error", "internal error")
	}
	text := fmt.Sprintf("Request to copy volume %s of %s to another host (%s): %s.", body.Volume, body.Entry, body.Mode, body.State)
	switch body.State {
	case "approved":
		text += body.Copy.text(body.volumeCopyAsk)
	case "declined":
		text += " The person declined it; nothing was copied."
	case "withdrawn":
		text += withdrawnText
	case "expired":
		text += " Nothing was copied. Ask again with request_volume_copy if it is still needed."
	default:
		text += " The person has not approved it yet."
	}
	return present(out, text)
}
