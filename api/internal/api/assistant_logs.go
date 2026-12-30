package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/uistream"
)

// How the support agent reads log lines (docs/spec-deploy-agent.md, D8), and how
// a saved secret that a line held is kept out of its answer.

const (
	toolEntryLogs    = "entry_logs"
	toolDeployDetail = "deploy_detail"

	routeEntryStatus = "POST /v1/projects/{id}/catalog/{name}/status"
	routeEntryLogs   = "POST /v1/projects/{id}/catalog/{name}/logs"

	assistantLogReads = 2 // in one turn
	assistantLogLines = 60
	assistantLogLine  = 200    // characters of one line
	assistantLogChars = 12_000 // of all lines
	// assistantLogHead is room for what stands above the lines.
	assistantLogHead = 1000
)

var errAssistantLogs = errors.New("no more log lines in this answer: answer with what you have")

// assistantLog is a result with log lines, oldest first.
type assistantLog struct {
	Now    time.Time        `json:"now"`
	Deploy *assistantDeploy `json:"deploy,omitempty"`
	// Note says whose lines they are when they are not the deploy's own.
	Note  string   `json:"note,omitempty"`
	Lines []string `json:"lines"`
	// More is set when older lines were left out.
	More bool `json:"more,omitempty"`
}

// text is the result for the model: the lines as they are, not as JSON strings.
func (l assistantLog) text() string {
	lines := l.Lines
	l.Lines = nil
	head, err := jsonPlain(struct {
		assistantLog
		Lines int `json:"lines"`
	}{l, len(lines)})
	if err != nil {
		return "The result could not be read."
	}
	return clipText(head, assistantLogHead-1) + "\n" + strings.Join(lines, "\n")
}

func (t *assistantTurn) takeLogRead() error {
	if t.logReads >= assistantLogReads {
		return errAssistantLogs
	}
	t.logReads++
	return nil
}

func (t *assistantTurn) entryLogs(ctx context.Context, in assistantInput) (any, error) {
	path, err := in.entryOnHost()
	if err != nil {
		return nil, err
	}
	if err := t.takeLogRead(); err != nil {
		return nil, err
	}
	var got struct {
		Lines     []string `json:"lines"`
		Truncated bool     `json:"truncated"`
	}
	if err := t.read(ctx, routeEntryLogs, path, nil, map[string]any{"host_id": in.HostID, "lines": assistantLogLines}, &got); err != nil {
		return nil, err
	}
	// The API audits no log read of a person or an AI app; this one a model chose.
	project, host := uuid.MustParse(in.ProjectID), uuid.MustParse(in.HostID)
	marked, p := t.asAssistant(ctx, "")
	t.s.auditOK(marked, p, store.AuditRow{ProjectID: &project, HostID: &host, Action: audit.ActionAssistantLogsRead, Detail: map[string]any{"entry": in.Entry}})
	return t.log(ctx, in, nil, got.Lines, got.Truncated)
}

func (t *assistantTurn) deployDetail(ctx context.Context, in assistantInput) (any, error) {
	path, err := in.entryOnHost()
	if err != nil {
		return nil, err
	}
	if !uuidIn(in.DeployID) {
		return nil, errAssistantInput
	}
	if err := t.takeLogRead(); err != nil {
		return nil, err
	}
	path["deploy_id"] = in.DeployID
	var got struct {
		Deploy assistantDeploy `json:"deploy"`
		Lines  []string        `json:"lines"`
	}
	if err := t.read(ctx, routeEntry+"/deploys/{deploy_id}", path, url.Values{"host_id": {in.HostID}}, nil, &got); err != nil {
		return nil, err
	}
	out, err := t.log(ctx, in, &got.Deploy, got.Lines, false)
	if log, ok := out.(assistantLog); ok && got.Deploy.Outcome == "forbidden_spec" && len(log.Lines) > 0 {
		log.Note = refusedDeployNote
		return log, err
	}
	return out, err
}

// refusedDeployNote goes with a deploy that the host refused: the agent then
// sends the log of the container that has the entry's name.
const refusedDeployNote = "The host refused this deploy, normally before a new container started. The reason says why. The lines are then from the container that was there before, so they do not explain it."

// log is lines as the model may have them. The route has already taken out the
// entry's saved secrets; the turn keeps them, for the answer.
func (t *assistantTurn) log(ctx context.Context, in assistantInput, deploy *assistantDeploy, lines []string, more bool) (any, error) {
	forms, err := t.s.entrySecretForms(ctx, uuid.MustParse(in.ProjectID), in.Entry)
	if err != nil {
		// Without the values nothing can say that the lines hold none.
		t.s.logger().Error("the assistant gets no log lines: a saved env value cannot be opened")
		return nil, errAssistantRead
	}
	if slices.Contains(forms, hideAll) {
		return nil, errAssistantRead
	}
	t.forms = mergeSecretForms(t.forms, forms)
	if deploy != nil {
		deploy.Reason = clipText(t.clean(logPreview.ReplaceAllString(deploy.Reason, "…")), assistantText)
	}
	lines, cut := logLines(t.clean(logPreview.ReplaceAllString(strings.Join(lines, "\n"), "…")))
	return assistantLog{Now: t.s.now().UTC().Truncate(time.Second), Deploy: deploy, Lines: lines, More: more || cut}, nil
}

// logPreview matches a shortened value and the … after it. Ordinary words
// before … lose four characters too.
var logPreview = regexp.MustCompile(`.{4}…`)

// logKeyEnd is the rest of a private key whose first line is not in the text.
var logKeyEnd = regexp.MustCompile(`(?s)^.*-----END [A-Z0-9 ]*PRIVATE KEY-----`)

// logLines are the newest lines of text under D8's limits, and whether older
// ones were left out.
func logLines(text string) (lines []string, cut bool) {
	text = logKeyEnd.ReplaceAllString(text, redacted)
	if strings.TrimSpace(text) == "" {
		return []string{}, false
	}
	lines = strings.Split(text, "\n")
	left, from := assistantLogChars, len(lines)
	for from > 0 && len(lines)-from < assistantLogLines {
		line := clipText(strings.TrimRight(lines[from-1], " \t\r"), assistantLogLine)
		if left -= len([]rune(line)) + 1; left < 0 {
			break
		}
		from--
		lines[from] = line
	}
	return lines[from:], from > 0
}

// entrySecretForms are the forms of every saved secret an entry's output can
// hold. It fails when one cannot be opened.
func (s *Server) entrySecretForms(ctx context.Context, projectID uuid.UUID, name string) ([]secretForm, error) {
	entry, err := s.Store.GetCatalogEntry(ctx, projectID, name)
	if err != nil {
		return nil, err
	}
	if entry.Kind != "image" {
		refs := entry.Spec.Program().EnvRefs()
		if !refs.Any() {
			return nil, nil
		}
		if s.Secrets == nil {
			return nil, errSecretsKey
		}
		values, failed := s.redactEnvValues(ctx, projectID, refs)
		if failed != nil {
			return nil, failed
		}
		return envSecretForms(values), nil
	}
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		return nil, err
	}
	if s.Secrets == nil {
		if needs, err := s.logsNeedKey(ctx, projectID, img); err != nil || needs {
			return nil, errors.Join(err, errSecretsKey)
		}
	}
	forms, failed := s.redactValuesCheck(ctx, projectID, entry.ID, img)
	if failed != nil {
		return nil, failed
	}
	return forms, nil
}

// clean is cleanText that also takes out the saved secrets of the entries whose
// log lines the turn has read.
func (t *assistantTurn) clean(s string) string {
	return cleanText(hideForms(s, t.forms))
}

// cleanModel is a turn's model whose words pass through the turn's clean before
// they reach the page. From the first log read on, one model call's words come
// out together when it ends: a secret can lie across two pieces of a stream.
type cleanModel struct {
	agent.Model
	turn *assistantTurn
}

func (m cleanModel) Stream(ctx context.Context, req agent.Request, w *uistream.Writer) (agent.Step, error) {
	if m.turn.logReads == 0 {
		return m.Model.Stream(ctx, req, w)
	}
	held := uistream.NewRecorder()
	step, err := m.Model.Stream(ctx, req, held)
	var open uistream.Delta
	flush := func() {
		if open.Delta != "" {
			open.Delta = m.turn.clean(open.Delta)
			w.Chunk(open)
		}
		open = uistream.Delta{}
	}
	for _, c := range held.Chunks() {
		switch c := c.(type) {
		case uistream.Delta:
			if open.ID != c.ID || open.Type != c.Type {
				flush()
			}
			c.Delta = open.Delta + c.Delta
			open = c
			continue
		case uistream.ToolInputDelta:
			continue // the whole input follows
		case uistream.ToolInputAvailable:
			flush()
			c.Input = m.turn.cleanJSON(c.Input)
			w.Chunk(c)
		default:
			flush()
			w.Chunk(c)
		}
	}
	flush()
	return step, err
}

// cleanJSON is raw with every string in it cleaned.
func (t *assistantTurn) cleanJSON(raw json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return json.RawMessage("{}")
	}
	var walk func(any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			return t.clean(v)
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case map[string]any:
			for k := range v {
				v[k] = walk(v[k])
			}
		}
		return v
	}
	out, err := json.Marshal(walk(v))
	if err != nil {
		return json.RawMessage("{}")
	}
	return out
}
