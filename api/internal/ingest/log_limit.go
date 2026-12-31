package ingest

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// logCheckReasons are the reasons of a failed check (agent-protocol v1.44).
var logCheckReasons = []string{"unhealthy", "down", "busy", "refused", "failed"}

// ParseLogCheck checks a log_limit frame: closed keys, the ranges and the words
// of agent-protocol v1.44 item 6. slug is "" for the host's web server.
func ParseLogCheck(raw []byte) (slug string, check store.LogCheck, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var in struct {
		V       int       `json:"v"`
		Type    string    `json:"type"`
		Project string    `json:"project"`
		Days    int       `json:"days"`
		At      time.Time `json:"at"`
		Result  string    `json:"result"`
		Entry   string    `json:"entry"`
		Reason  string    `json:"reason"`
	}
	if err := dec.Decode(&in); err != nil {
		return "", store.LogCheck{}, &Reject{Reason: "shape"}
	}
	switch {
	case in.Project != "" && !printable(in.Project, 80):
		return "", store.LogCheck{}, &Reject{Reason: "project"}
	case in.Days < store.LogDaysMin || in.Days > store.LogDaysMax:
		return "", store.LogCheck{}, &Reject{Reason: "days"}
	case in.At.IsZero():
		return "", store.LogCheck{}, &Reject{Reason: "at"}
	case in.Entry != "" && !catalog.ValidImageName(in.Entry):
		return "", store.LogCheck{}, &Reject{Reason: "entry"}
	case in.Result == "ok" && in.Entry == "" && in.Reason == "":
	case in.Result == "error" && slices.Contains(logCheckReasons, in.Reason):
	default:
		return "", store.LogCheck{}, &Reject{Reason: "result"}
	}
	at := in.At.UTC()
	return in.Project, store.LogCheck{Days: in.Days, At: &at, Entry: in.Entry, Reason: in.Reason}, nil
}
