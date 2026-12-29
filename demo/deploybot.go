package demo

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// entryName is the one catalog entry each seat project has.
	entryName = "app"
	// readTimeout ends a status or log read; the next one comes seconds later.
	readTimeout = 20 * time.Second
	// changeTimeout covers a plan and its confirm: the MCP server answers a
	// long deploy after 50 seconds with "still running".
	changeTimeout = 100 * time.Second
	logLines      = 50
)

// toolError is a refusal by a Deploybot tool: its stable code, never its text.
type toolError struct{ tool, code string }

func (e *toolError) Error() string { return e.tool + ": " + e.code }

// errAccount means the signed-in account is not the demo's own.
var errAccount = errors.New("the signed-in account does not hold exactly the seat projects")

// deploybot calls the hosted MCP server as the demo account. It knows the
// seat projects only: every call takes a seat, so no caller can name a
// project, a host or an image.
type deploybot struct {
	cfg   config
	grant *grant
	http  *http.Client

	mu       sync.Mutex
	session  *mcp.ClientSession
	projects map[string]string // seat slug to project id, once checked
}

func newDeploybot(cfg config, g *grant) *deploybot {
	d := &deploybot{cfg: cfg, grant: g}
	d.http = &http.Client{
		Transport: bearer{g, http.DefaultTransport},
		// bearer signs every request, so a redirect would hand the token to its target.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return d
}

// bearer adds the demo account's access token to each request.
type bearer struct {
	grant *grant
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	tok, err := b.grant.token(r.Context())
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+tok)
	res, err := b.next.RoundTrip(r)
	if err == nil && res.StatusCode == http.StatusUnauthorized {
		b.grant.rejected(tok)
	}
	return res, err
}

func (d *deploybot) connect(ctx context.Context) (*mcp.ClientSession, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session != nil {
		return d.session, nil
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "deploybot-demo", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: d.cfg.MCPResource, HTTPClient: d.http, MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, err
	}
	d.session = s
	return s, nil
}

// call runs one tool and reads its structured result into out. The errors it
// returns hold no answer text, so they are safe to log.
func (d *deploybot) call(ctx context.Context, tool string, args map[string]any, out any) error {
	s, err := d.connect(ctx)
	if err != nil {
		return d.callError(tool, err)
	}
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		// The transport or the protocol failed: start a new session next time.
		d.mu.Lock()
		if d.session == s {
			d.session = nil
		}
		d.mu.Unlock()
		return d.callError(tool, err)
	}
	if res.IsError {
		code := "error"
		if len(res.Content) > 0 {
			if text, ok := res.Content[0].(*mcp.TextContent); ok {
				if c, _, found := strings.Cut(text.Text, ":"); found && len(c) <= 40 && !strings.ContainsAny(c, " \n\t") {
					code = c
				}
			}
		}
		return &toolError{tool, code}
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil || json.Unmarshal(raw, out) != nil {
		return fmt.Errorf("%s: the answer was not usable", tool)
	}
	return nil
}

func (d *deploybot) callError(tool string, err error) error {
	if !d.grant.signedIn() {
		return errNoGrant
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%s: no answer in time", tool)
	}
	return fmt.Errorf("%s: the MCP server could not be reached", tool)
}

// checkAccount learns the seat projects' ids and makes sure that the account is
// an admin of those projects and nothing more there: with any other account a
// visitor's button would act with that account's rights. The personal
// organization that a first sign-in creates does not count; setup removes it.
func (d *deploybot) checkAccount(ctx context.Context) error {
	d.mu.Lock()
	known := d.projects != nil
	d.mu.Unlock()
	if known {
		return nil
	}
	var me struct {
		Projects []struct {
			ID   string `json:"id"`
			Slug string `json:"slug"`
			Org  string `json:"org_id"`
			Role string `json:"role"`
			Via  string `json:"via"`
		} `json:"projects"`
		Orgs []struct {
			ID string `json:"id"`
		} `json:"orgs"`
	}
	if err := d.call(ctx, "list_projects", map[string]any{}, &me); err != nil {
		return err
	}
	ids := map[string]string{}
	for _, p := range me.Projects {
		if p.Role != "admin" || p.Via != "member" {
			return errAccount
		}
		for _, o := range me.Orgs {
			if o.ID == p.Org {
				return errAccount
			}
		}
		ids[p.Slug] = p.ID
	}
	if len(me.Projects) != seatCount {
		return errAccount
	}
	for n := 1; n <= seatCount; n++ {
		if !uuidPattern.MatchString(ids[seatSlug(n)]) {
			return errAccount
		}
	}
	d.mu.Lock()
	d.projects = ids
	d.mu.Unlock()
	return nil
}

// forgetAccount drops what was learned from a grant that is gone.
func (d *deploybot) forgetAccount() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.projects, d.session = nil, nil
}

// projectID is the id of a seat's project, "" before the account is checked.
func (d *deploybot) projectID(slug string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.projects[slug]
}

func (d *deploybot) args(slug string, more map[string]any) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	args := map[string]any{"project_id": d.projects[slug], "entry": entryName}
	for k, v := range more {
		args[k] = v
	}
	return args
}

// confirmed is what a confirm answers, for every kind of plan.
type confirmed struct {
	Deploy *struct {
		Outcome string `json:"outcome"`
		Digest  string `json:"digest"`
	} `json:"deploy"`
	State  string  `json:"state"`
	EndsBy *string `json:"ends_by"`
}

// change makes a plan with tool and confirms it. A visitor's button is the
// person's word here: what each button does is fixed, so there is no plan
// text to show.
func (d *deploybot) change(ctx context.Context, tool string, args map[string]any, onHost bool) (confirmed, error) {
	ctx, cancel := context.WithTimeout(ctx, changeTimeout)
	defer cancel()
	key := "demo-" + rand.Text()
	args["idempotency_key"] = key
	var plan struct {
		ID string `json:"confirmation_id"`
	}
	var out confirmed
	if err := d.call(ctx, tool, args, &plan); err != nil {
		return out, err
	}
	confirm := map[string]any{"confirmation_id": plan.ID, "idempotency_key": key}
	if onHost {
		confirm["project_id"], confirm["entry"] = args["project_id"], args["entry"]
	}
	return out, d.call(ctx, "confirm", confirm, &out)
}

func (d *deploybot) setImage(ctx context.Context, slug string, v version) error {
	_, err := d.change(ctx, "set_entry_image", d.args(slug, map[string]any{"image": d.cfg.image(v)}), false)
	return err
}

// onHost runs one of the tools that act on the seat's container.
func (d *deploybot) onHost(ctx context.Context, slug, tool string, more map[string]any) (confirmed, error) {
	args := d.args(slug, more)
	args["host_id"] = d.cfg.HostID
	return d.change(ctx, tool, args, true)
}

type entryStatus struct {
	State  string `json:"state"`
	Digest string `json:"digest"`
	// The rest is for the console.
	Container string     `json:"container"`
	ExitCode  *int       `json:"exit_code"`
	Restarts  int        `json:"restart_count"`
	StartedAt *time.Time `json:"started_at"`
	Ports     []int      `json:"ports"`
}

func (d *deploybot) status(ctx context.Context, slug string) (entryStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var out entryStatus
	err := d.call(ctx, "entry_status", d.args(slug, map[string]any{"host_id": d.cfg.HostID}), &out)
	return out, err
}

func (d *deploybot) logs(ctx context.Context, slug string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var out struct {
		Lines []string `json:"lines"`
	}
	err := d.call(ctx, "entry_logs", d.args(slug, map[string]any{"host_id": d.cfg.HostID, "lines": logLines}), &out)
	if len(out.Lines) > logLines {
		out.Lines = out.Lines[len(out.Lines)-logLines:]
	}
	return out.Lines, err
}

// health is the last health report Deploybot holds for the seat's service,
// and when it was made. It asks the API only, never the host.
func (d *deploybot) health(ctx context.Context, slug string) (status string, at time.Time, err error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	var out struct {
		Items []struct {
			Entry  *string `json:"catalog_entry"`
			GoneAt *string `json:"gone_at"`
			Health struct {
				Status string     `json:"status"`
				At     *time.Time `json:"last_checked_at"`
			} `json:"health"`
		} `json:"items"`
	}
	args := d.args(slug, map[string]any{"view": "deploybot"})
	delete(args, "entry")
	if err := d.call(ctx, "list_services", args, &out); err != nil {
		return "", time.Time{}, err
	}
	for _, it := range out.Items {
		if it.Entry != nil && *it.Entry == entryName && it.GoneAt == nil && it.Health.At != nil {
			return it.Health.Status, *it.Health.At, nil
		}
	}
	return "", time.Time{}, nil
}
