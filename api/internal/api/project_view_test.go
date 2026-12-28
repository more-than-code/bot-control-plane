package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The view-only token for one project (oauth-v1 v1.7, api-v1 v1.127,
// docs/spec-public-demo.md part B).

// viewFX is an owner with two projects and a client named in the setting.
type viewFX struct {
	*oauthFX
	client  auth.RegisteredClient
	owner   uuid.UUID
	console string
	access  string
	refresh string
	project store.Project
	other   store.Project
}

func newViewFX(t *testing.T) *viewFX {
	t.Helper()
	f := &viewFX{oauthFX: newOAuthFX(t)}
	f.client, f.console, f.access, f.refresh, _, _ = f.issue(t)
	f.owner = f.onlyUser(t)
	f.name(t, f.client.ClientID)
	f.project = f.newProject(t, f.owner, "seen")
	f.other = f.newProject(t, f.owner, "unseen")
	return f
}

// name restarts sign-in with the given clients in the setting.
func (f *viewFX) name(t *testing.T, clients ...string) {
	t.Helper()
	authn := auth.New(f.mem, config.Config{PublicOrigin: oauthIssuer, ConsoleOrigin: oauthConsole, MCPResource: oauthResource, ProjectViewClients: clients}, f.clk.Now)
	if err := authn.SetMCPClientSecret(context.Background(), mcpSecret); err != nil {
		t.Fatal(err)
	}
	f.srv.Auth = authn
}

func (f *viewFX) newProject(t *testing.T, owner uuid.UUID, slug string) store.Project {
	t.Helper()
	p, err := seedProject(context.Background(), f.mem, f.mem.PersonalOrg(owner), owner, slug, slug, f.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *viewFX) form(project uuid.UUID) url.Values {
	form := accessForm(f.access)
	form.Set("client_id", f.client.ClientID)
	form.Set("scope", "project_view")
	form.Set("project_id", project.String())
	return form
}

func (f *viewFX) view(t *testing.T, project uuid.UUID) string {
	t.Helper()
	rec := f.token(f.form(project), "", "")
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	tok, _ := out["access_token"].(string)
	if rec.Code != http.StatusOK || tok == "" || out["refresh_token"] != nil || out["expires_in"] != float64(300) ||
		out["scope"] != "project_view" || out["issued_token_type"] != exchangeType || out["token_type"] != "Bearer" {
		t.Fatalf("exchange %d %v", rec.Code, out["error"])
	}
	return tok
}

var pathParam = regexp.MustCompile(`\{[a-z_]+\}`)

// fillPath puts project in {id} under /v1/projects and a new id in every other
// path parameter.
func fillPath(path string, project uuid.UUID) string {
	path = strings.Replace(path, "/v1/projects/{id}", "/v1/projects/"+project.String(), 1)
	return pathParam.ReplaceAllString(path, uuid.NewString())
}

func TestProjectViewRoutes(t *testing.T) {
	routes := map[string]route{}
	for _, rt := range contractRoutes() {
		routes[rt.pattern] = rt
	}
	for _, pattern := range projectViewRoutes {
		rt, ok := routes[pattern]
		if !ok {
			t.Errorf("%s is not a registered route", pattern)
			continue
		}
		if rt.public || rt.delegated != delegatedAllow {
			t.Errorf("%s: a delegated session may not read it, so a view token may not either", pattern)
		}
		if !strings.HasPrefix(pattern+"/", "GET /v1/projects/{id}/") {
			t.Errorf("%s is not a read that names its project", pattern)
		}
	}
}

// A view token is an unknown token on every registered route but the marked
// ones, in the header and as the console's cookie, and in both spellings.
func TestProjectViewRefusedElsewhere(t *testing.T) {
	f := newViewFX(t)
	tok := f.view(t, f.project.ID)
	f.srv.ConsoleEmbed, f.srv.ConsoleOrigin = true, oauthConsole // cookies count on this host
	send := func(method, path, bearer, cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != "" {
			req.Host = strings.TrimPrefix(oauthConsole, "http://")
			req.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		return rec
	}
	if rec := send(http.MethodGet, "/v1/projects/"+f.project.ID.String(), "", sessionCookie+"="+f.console); rec.Code != http.StatusOK {
		t.Fatalf("the console's own cookie: %d", rec.Code)
	}
	walked := 0
	for _, rt := range contractRoutes() {
		method, path, _ := strings.Cut(rt.pattern, " ")
		path = fillPath(path, f.project.ID)
		if rt.public {
			// These take no session. One that looks for one must not find it.
			if got, unknown := send(method, path, tok, "").Code, send(method, path, "unknown-token", "").Code; got != unknown {
				t.Errorf("%s: %d, an unknown token gets %d", rt.pattern, got, unknown)
			}
			if got, unknown := send(method, path, "", sessionCookie+"="+tok).Code, send(method, path, "", sessionCookie+"="+strings.Repeat("u", 43)).Code; got != unknown {
				t.Errorf("%s with the cookie: %d, an unknown one gets %d", rt.pattern, got, unknown)
			}
			continue
		}
		walked++
		for _, bearer := range []string{tok, "project_view:" + tok} {
			if bearer == tok && slices.Contains(projectViewRoutes, rt.pattern) {
				continue
			}
			got, unknown := send(method, path, bearer, ""), send(method, path, "unknown-token", "")
			if got.Code != http.StatusUnauthorized || got.Code != unknown.Code || got.Body.String() != unknown.Body.String() {
				t.Errorf("%s: %d %s, want the answer of an unknown token (%d)", rt.pattern, got.Code, got.Body.String(), unknown.Code)
			}
		}
		if rec := send(method, path, "", sessionCookie+"="+tok); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with the cookie: %d", rt.pattern, rec.Code)
		}
	}
	// The console host's browser routes know no view token either.
	browser := f.srv.browserRoutes()
	if len(browser) < 13 {
		t.Fatalf("only %d browser routes", len(browser))
	}
	for pattern := range browser {
		method, path, _ := strings.Cut(pattern, " ")
		unknown := send(method, path, "", sessionCookie+"="+strings.Repeat("u", 43))
		for name, got := range map[string]*httptest.ResponseRecorder{
			"cookie": send(method, path, "", sessionCookie+"="+tok),
			"bearer": send(method, path, tok, sessionCookie+"="+strings.Repeat("u", 43)),
		} {
			if got.Code != unknown.Code || got.Body.String() != unknown.Body.String() {
				t.Errorf("%s as %s: %d %s, an unknown token gets %d", pattern, name, got.Code, got.Body.String(), unknown.Code)
			}
		}
	}
	if walked < 150 {
		t.Fatalf("walked only %d routes", walked)
	}
	// Nor is it a token to exchange, to sign out with, or to revoke.
	oauthErr(t, f.exchange(accessForm(tok), store.ClientMCP, mcpSecret), http.StatusBadRequest, "invalid_grant")
	again := f.form(f.project.ID)
	again.Set("subject_token", tok)
	oauthErr(t, f.token(again, "", ""), http.StatusBadRequest, "invalid_grant")
	if f.live(t, tok) || f.live(t, "project_view:"+tok) {
		t.Fatal("the plain lookup finds a view token")
	}
	// What an older server does: look up the bare hash, any kind.
	for _, value := range []string{tok, "project_view:" + tok} {
		if _, _, err := f.mem.GetSession(context.Background(), secret.Hash(value), f.clk.Now()); err == nil {
			t.Fatal("the bare hash finds a view token")
		}
	}
}

func TestProjectViewReads(t *testing.T) {
	f := newViewFX(t)
	ctx := context.Background()
	entry := f.imageEntry(t, f.project.ID)
	grants, err := f.mem.ListCatalogGrants(ctx, entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.mem.ReplaceCatalogGrants(ctx, f.project.ID, entry.Name, append(grants, store.CatalogGrant{Subject: "user:" + f.owner.String(), Actions: []string{"deploy"}})); err != nil {
		t.Fatal(err)
	}
	tok := f.view(t, f.project.ID)
	base := "/v1/projects/" + f.project.ID.String()
	for _, tail := range []string{"", "/hosts", "/catalog", "/services", "/routes"} {
		if rec := f.do(http.MethodGet, base+tail, "", "", tok); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", tail, rec.Code, rec.Body.String())
		}
	}
	host := uuid.NewString()
	if rec := f.do(http.MethodGet, base+"/catalog/"+entry.Name+"/deploys?host_id="+host, "", "", tok); rec.Code != http.StatusOK {
		t.Errorf("deploys: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(http.MethodGet, base+"/catalog/"+entry.Name+"/deploys/"+uuid.NewString()+"?host_id="+host, "", "", tok); rec.Code != http.StatusNotFound {
		t.Errorf("one deploy that is not there: %d %s", rec.Code, rec.Body.String())
	}

	// The owner is a viewer here, without the grant made to them by name.
	if body := f.do(http.MethodGet, base, "", "", tok).Body.String(); !strings.Contains(body, `"role":"viewer"`) {
		t.Errorf("project %s", body)
	}
	body := f.do(http.MethodGet, base+"/catalog", "", "", tok).Body.String()
	if !strings.Contains(body, entry.Name) || !strings.Contains(body, `"my_actions":["logs","status"]`) {
		t.Errorf("catalog %s", body)
	}

	// Another project of the same person, and one that isn't there.
	for _, id := range []string{f.other.ID.String(), uuid.NewString(), "nonsense"} {
		for _, pattern := range projectViewRoutes {
			path := strings.Replace(strings.TrimPrefix(pattern, "GET "), "{id}", id, 1)
			if rec := f.do(http.MethodGet, pathParam.ReplaceAllString(path, uuid.NewString()), "", "", tok); rec.Code != http.StatusNotFound {
				t.Errorf("%s of %s: %d", pattern, id, rec.Code)
			}
		}
	}
	// The usual kinds still read as before.
	if body := f.do(http.MethodGet, base, "", "", f.console).Body.String(); !strings.Contains(body, `"role":"owner"`) {
		t.Errorf("console %s", body)
	}
}

func (f *viewFX) imageEntry(t *testing.T, project uuid.UUID) store.CatalogEntry {
	t.Helper()
	body := `{"kind":"image","name":"app","spec":{"kind":"service","image":"nginx"}}`
	rec := f.do(http.MethodPost, "/v1/projects/"+project.String()+"/catalog", body, "application/json", f.console)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create entry %d %s", rec.Code, rec.Body.String())
	}
	entries, err := f.mem.ListCatalogEntries(context.Background(), project)
	if err != nil || len(entries) != 1 {
		t.Fatal(err)
	}
	return entries[0]
}

func TestProjectViewEnds(t *testing.T) {
	read := func(f *viewFX, tok string) int {
		return f.do(http.MethodGet, "/v1/projects/"+f.project.ID.String(), "", "", tok).Code
	}
	ends := map[string]func(t *testing.T, f *viewFX){
		"5 minutes": func(_ *testing.T, f *viewFX) { f.clk.Advance(5 * time.Minute) },
		"the grant is revoked": func(t *testing.T, f *viewFX) {
			form := url.Values{"token": {f.refresh}, "client_id": {f.client.ClientID}}
			if rec := f.revoke(form, "", ""); rec.Code != http.StatusOK {
				t.Fatal(rec.Code)
			}
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			f := newViewFX(t)
			tok := f.view(t, f.project.ID)
			if got := read(f, tok); got != http.StatusOK {
				t.Fatalf("before: %d", got)
			}
			end(t, f)
			if got := read(f, tok); got != http.StatusUnauthorized {
				t.Fatalf("after: %d", got)
			}
		})
	}
	t.Run("the person leaves the project", func(t *testing.T) {
		f := newViewFX(t)
		boss := f.user(t, "boss@example.com")
		p := f.newProject(t, boss.ID, "shared")
		if _, err := seedMember(context.Background(), f.mem, p.ID, f.owner, "admin", boss.ID, f.clk.Now()); err != nil {
			t.Fatal(err)
		}
		f.project = p
		tok := f.view(t, p.ID)
		if got := read(f, tok); got != http.StatusOK {
			t.Fatalf("before: %d", got)
		}
		if _, err := f.mem.RemoveMember(context.Background(), p.ID, f.owner, f.owner); err != nil {
			t.Fatal(err)
		}
		if got := read(f, tok); got != http.StatusNotFound {
			t.Fatalf("after: %d", got)
		}
	})
}

func TestProjectViewExchangeRefused(t *testing.T) {
	with := func(key, value string) func(*viewFX, url.Values) {
		return func(_ *viewFX, form url.Values) { form.Set(key, value) }
	}
	cases := []struct {
		name, code string
		change     func(t *testing.T, f *viewFX, form url.Values)
	}{
		{"empty setting", "unauthorized_client", func(t *testing.T, f *viewFX, _ url.Values) { f.name(t) }},
		{"another client in the setting", "unauthorized_client", func(t *testing.T, f *viewFX, _ url.Values) { f.name(t, "someone-else") }},
		{"no scope", "unauthorized_client", func(_ *testing.T, f *viewFX, form url.Values) { with("scope", "")(f, form) }},
		{"wider scope", "unauthorized_client", func(_ *testing.T, f *viewFX, form url.Values) { with("scope", "deploybot project_view")(f, form) }},
		{"no project", "invalid_request", func(_ *testing.T, f *viewFX, form url.Values) { with("project_id", "")(f, form) }},
		{"no subject", "invalid_request", func(_ *testing.T, f *viewFX, form url.Values) { with("subject_token", "")(f, form) }},
		{"other resource", "invalid_target", func(_ *testing.T, f *viewFX, form url.Values) { with("resource", oauthResource)(f, form) }},
		{"refresh token", "invalid_grant", func(_ *testing.T, f *viewFX, form url.Values) { form.Set("subject_token", f.refresh) }},
		{"console token", "invalid_grant", func(_ *testing.T, f *viewFX, form url.Values) { form.Set("subject_token", f.console) }},
		{"another client's token", "invalid_grant", func(t *testing.T, f *viewFX, form url.Values) {
			second := f.register(t, "Second", oauthRedirect)
			f.name(t, f.client.ClientID, second.ClientID)
			form.Set("client_id", second.ClientID)
		}},
		{"expired token", "invalid_grant", func(_ *testing.T, f *viewFX, _ url.Values) { f.clk.Advance(61 * time.Minute) }},
		{"ended grant", "invalid_grant", func(_ *testing.T, f *viewFX, _ url.Values) {
			f.revoke(url.Values{"token": {f.refresh}, "client_id": {f.client.ClientID}}, "", "")
		}},
		{"a project without a role", "invalid_grant", func(t *testing.T, f *viewFX, form url.Values) {
			form.Set("project_id", f.newProject(t, f.user(t, "stranger@example.com").ID, "theirs").ID.String())
		}},
		{"no such project", "invalid_grant", func(_ *testing.T, f *viewFX, form url.Values) { with("project_id", uuid.NewString())(f, form) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newViewFX(t)
			form := f.form(f.project.ID)
			tc.change(t, f, form)
			oauthErr(t, f.token(form, "", ""), http.StatusBadRequest, tc.code)
			if n := viewAudits(f); n != 0 {
				t.Fatalf("%d audit rows", n)
			}
		})
	}
}

func viewAudits(f *viewFX) int {
	n := 0
	for _, row := range f.mem.AllAudits() {
		if row.Action == audit.ActionOAuthProjectView {
			n++
		}
	}
	return n
}

func TestProjectViewAuditAndLimit(t *testing.T) {
	f := newViewFX(t)
	tok := f.view(t, f.project.ID)
	rows := mustAudit(f.mem.AllAudits())
	if viewAudits(f) != 1 || !auditHas(f.mem.AllAudits(), audit.ActionOAuthProjectView, audit.DecisionAllowed, audit.ViaMCP) {
		t.Fatalf("audit %s", rows)
	}
	if !strings.Contains(string(rows), f.client.ClientID) || strings.Contains(string(rows), tok) {
		t.Fatal("the row must name the client and never hold the token")
	}
	// Unlike the MCP server's exchange, this one counts for the address.
	for range 200 {
		if f.token(f.form(f.project.ID), "", "").Code == http.StatusTooManyRequests {
			return
		}
	}
	t.Fatal("the exchange is not limited")
}
