package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	account "github.com/more-than-code/product-kit/server/account"
)

// A person's own profile (api-v1 v1.123, docs/spec-profile-page.md).

func pictureFile(t *testing.T, kind string, width, height int) string {
	t.Helper()
	var b bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, width, height))
	var err error
	if kind == "png" {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func ownUser(t *testing.T, w *world, token string) (name, avatar string) {
	t.Helper()
	status, env := w.do(token, http.MethodGet, "/v1/me", "")
	if status != http.StatusOK {
		t.Fatalf("me %d", status)
	}
	u := env.Payload.(map[string]any)["user"].(map[string]any)
	return u["name"].(string), u["avatar_url"].(string)
}

func getAvatar(t *testing.T, w *world, token, path string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, w.http.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := w.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var b bytes.Buffer
	if _, err := b.ReadFrom(res.Body); err != nil {
		t.Fatal(err)
	}
	return res, b.String()
}

func TestProfileName(t *testing.T) {
	w := newWorld(t)
	alex := w.user("alex@ex.com", "Alex")
	tok := w.token(alex.ID)
	for what, name := range map[string]string{
		"empty": " ", "too long": strings.Repeat("a", 101), "a line break": "a\nb", "turned around": "Joe\u202egnp",
		"hidden": "Joe\u200b", "nothing to see": "\u200d",
	} {
		body, _ := json.Marshal(map[string]string{"name": name})
		if status, env := w.do(tok, http.MethodPut, "/v1/me/profile", string(body)); status != http.StatusBadRequest || env.Code != "invalid_name" {
			t.Errorf("%s: %d %s", what, status, env.Code)
		}
	}
	if status, env := w.do(tok, http.MethodPut, "/v1/me/profile", `{"name":"x","email":"y@ex.com"}`); status != http.StatusBadRequest || env.Code != "bad_request" {
		t.Fatalf("another field %d %s", status, env.Code)
	}
	status, env := w.do(tok, http.MethodPut, "/v1/me/profile", `{"name":"  陈 Alex  "}`)
	if u, _ := env.Payload.(map[string]any); status != http.StatusOK || u["name"] != "陈 Alex" || u["email"] != "alex@ex.com" || u["id"] != alex.ID.String() {
		t.Fatalf("saved %d %v", status, env)
	}
	if name, _ := ownUser(t, w, tok); name != "陈 Alex" {
		t.Fatalf("name %q", name)
	}
	// The row says that the name changed, never to what.
	rows := 0
	for _, a := range w.mem.AllAudits() {
		if a.Action == audit.ActionProfileName {
			rows++
			if a.Decision != audit.DecisionAllowed || strings.Contains(string(a.Detail), "Alex") {
				t.Fatalf("row %+v", a)
			}
		}
	}
	if rows != 1 {
		t.Fatalf("%d rows", rows)
	}
}

func TestProfilePicture(t *testing.T) {
	w := newWorld(t)
	alex, mira := w.user("alex@ex.com", "Alex"), w.user("mira@ex.com", "Mira")
	tok, miraTok := w.token(alex.ID), w.token(mira.ID)
	own := "/v1/users/" + alex.ID.String() + "/avatar"
	for what, c := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"nothing":            {"", 400, "invalid_picture"},
		"a text file":        {"hello.png", 400, "invalid_picture"},
		"an SVG":             {`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`, 400, "invalid_picture"},
		"a GIF":              {"GIF89a\x01\x00\x01\x00\x00\x00\x00;", 400, "invalid_picture"},
		"2000 by 2000":       {pictureFile(t, "png", 2000, 2000), 400, "invalid_picture"},
		"not square":         {pictureFile(t, "jpeg", 256, 200), 400, "invalid_picture"},
		"300 KiB":            {pictureFile(t, "png", 256, 256) + strings.Repeat("x", 300<<10), 413, "picture_too_large"},
		"one byte too large": {strings.Repeat("x", 256<<10+1), 413, "picture_too_large"},
	} {
		if status, env := w.do(tok, http.MethodPut, "/v1/me/avatar", c.body); status != c.status || env.Code != c.code {
			t.Errorf("%s: %d %s", what, status, env.Code)
		}
	}
	if _, avatar := ownUser(t, w, tok); avatar != "" {
		t.Fatalf("a refused picture was kept: %q", avatar)
	}

	upload := func(kind string, side int) string {
		t.Helper()
		status, env := w.do(tok, http.MethodPut, "/v1/me/avatar", pictureFile(t, kind, side, side))
		if status != http.StatusOK {
			t.Fatalf("upload %d %s", status, env.Code)
		}
		url := env.Payload.(map[string]any)["avatar_url"].(string)
		if _, avatar := ownUser(t, w, tok); avatar != url || !strings.HasPrefix(url, own+"?v=") {
			t.Fatalf("answered %q, me says %q", url, avatar)
		}
		return url
	}
	first := upload("png", 512)
	second := upload("jpeg", 256)
	if first == second {
		t.Fatal("another picture has the same address")
	}
	for path, cache := range map[string]string{second: "private, max-age=31536000, immutable", first: "private, no-cache", own: "private, no-cache"} {
		res, body := getAvatar(t, w, miraTok, path)
		if res.StatusCode != http.StatusOK || body != pictureFile(t, "jpeg", 256, 256) {
			t.Fatalf("%s: %d, %d bytes", path, res.StatusCode, len(body))
		}
		for name, want := range map[string]string{
			"Content-Type": "image/jpeg", "X-Content-Type-Options": "nosniff", "Content-Disposition": "attachment",
			"Content-Security-Policy": "default-src 'none'; sandbox", "Cross-Origin-Resource-Policy": "same-origin", "Cache-Control": cache,
		} {
			if got := res.Header.Get(name); got != want {
				t.Errorf("%s: %s %q, want %q", path, name, got, want)
			}
		}
	}

	// No account, no picture, no id and a disabled account answer alike.
	_, missing := getAvatar(t, w, tok, "/v1/users/"+uuid.NewString()+"/avatar")
	same := func(what, path string) {
		t.Helper()
		if res, body := getAvatar(t, w, tok, path); res.StatusCode != http.StatusNotFound || body != missing {
			t.Fatalf("%s: %d %s", what, res.StatusCode, body)
		}
	}
	same("no picture", "/v1/users/"+mira.ID.String()+"/avatar")
	same("no id", "/v1/users/x/avatar")
	if status, _ := w.do(tok, http.MethodDelete, "/v1/me/avatar", ""); status != http.StatusNoContent {
		t.Fatalf("remove %d", status)
	}
	same("removed", second)
	if _, avatar := ownUser(t, w, tok); avatar != "" {
		t.Fatalf("removed, still %q", avatar)
	}
}

// TestProfileSessions: the five routes are for a signed-in person in the
// console, not for an agent.
func TestProfileSessions(t *testing.T) {
	w := newWorld(t)
	alex := w.user("alex@ex.com", "Alex")
	for _, c := range [][3]string{
		{http.MethodPut, "/v1/me/profile", `{"name":"x"}`}, {http.MethodPut, "/v1/me/avatar", "x"}, {http.MethodDelete, "/v1/me/avatar", ""},
		{http.MethodGet, "/v1/me/activity", ""}, {http.MethodGet, "/v1/users/" + alex.ID.String() + "/avatar", ""},
	} {
		if status, _ := w.do("", c[0], c[1], c[2]); status != http.StatusUnauthorized {
			t.Errorf("%s %s signed out: %d", c[0], c[1], status)
		}
		if status, env := w.do(tokenKind(t, w, alex.ID, store.KindDelegated), c[0], c[1], c[2]); status != http.StatusForbidden || env.Code != "forbidden" {
			t.Errorf("%s %s for an agent: %d %s", c[0], c[1], status, env.Code)
		}
	}
}

func TestProfileLimit(t *testing.T) {
	w := newWorld(t)
	alex, mira := w.user("alex@ex.com", "Alex"), w.user("mira@ex.com", "Mira")
	tok := w.token(alex.ID)
	picture := pictureFile(t, "png", 64, 64)
	for i := range 20 {
		method, path, body := http.MethodPut, "/v1/me/profile", `{"name":"Al"}`
		switch i % 3 {
		case 1:
			path, body = "/v1/me/avatar", picture
		case 2:
			method, path, body = http.MethodDelete, "/v1/me/avatar", ""
		}
		if status, env := w.do(tok, method, path, body); status >= 300 {
			t.Fatalf("change %d: %d %s", i+1, status, env.Code)
		}
		// One that is refused saves nothing and does not count.
		if status, _ := w.do(tok, http.MethodPut, "/v1/me/profile", `{"name":""}`); status != http.StatusBadRequest {
			t.Fatalf("empty name %d", status)
		}
	}
	for _, c := range [][3]string{{http.MethodPut, "/v1/me/profile", `{"name":"B"}`}, {http.MethodPut, "/v1/me/avatar", picture}, {http.MethodDelete, "/v1/me/avatar", ""}} {
		if status, env := w.do(tok, c[0], c[1], c[2]); status != http.StatusTooManyRequests || env.Code != "rate_limited" {
			t.Fatalf("%s %s over the limit: %d %s", c[0], c[1], status, env.Code)
		}
	}
	if status, _ := w.do(w.token(mira.ID), http.MethodPut, "/v1/me/profile", `{"name":"Mi"}`); status != http.StatusOK {
		t.Fatalf("somebody else %d", status)
	}
}

// TestMemberPictures: a member's picture is in both member lists for people,
// and left out for an agent.
func TestMemberPictures(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	owner, admin, viewer := w.user("o@ex.com", "O"), w.user("a@ex.com", "A"), w.user("v@ex.com", "V")
	sc := w.scene(owner, admin, viewer, w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	if _, err := seedOrgMember(ctx, w.mem, sc.project.OrgID, viewer.ID, "member", owner.ID, w.now); err != nil {
		t.Fatal(err)
	}
	if err := w.mem.PutAvatar(ctx, viewer.ID, store.Avatar{ContentType: "image/png", Data: []byte("x"), Version: "0123456789abcdef"}, w.now); err != nil {
		t.Fatal(err)
	}
	picture := func(token, path string) (url any, there bool) {
		t.Helper()
		status, env := w.do(token, http.MethodGet, path, "")
		if status != http.StatusOK {
			t.Fatalf("%s: %d", path, status)
		}
		for _, item := range env.Payload.(map[string]any)["items"].([]any) {
			if m := item.(map[string]any); m["user_id"] == viewer.ID.String() {
				url, there = m["avatar_url"]
				return url, there
			}
		}
		t.Fatalf("%s: not in the list", path)
		return nil, false
	}
	want := store.AvatarPath(viewer.ID, "0123456789abcdef")
	members := "/v1/projects/" + sc.project.ID.String() + "/members"
	for _, id := range []uuid.UUID{owner.ID, admin.ID, viewer.ID} {
		if url, _ := picture(w.token(id), members); url != want {
			t.Fatalf("project members: %v", url)
		}
	}
	if url, _ := picture(w.token(owner.ID), "/v1/orgs/"+sc.project.OrgID.String()+"/members"); url != want {
		t.Fatalf("org members: %v", url)
	}
	if url, there := picture(tokenKind(t, w, owner.ID, store.KindDelegated), members); there {
		t.Fatalf("an agent reads %v", url)
	}
}

func TestOwnActivity(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	owner, admin := w.user("o@ex.com", "O"), w.user("a@ex.com", "A")
	sc := w.scene(owner, admin, w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	code := "forbidden"
	record := func(row store.AuditRow) {
		t.Helper()
		row.ActorUserID = &admin.ID
		if row.Decision == "" {
			row.Decision = audit.DecisionAllowed
		}
		if row.Via == "" {
			row.Via = audit.ViaConsole
		}
		if err := w.mem.InsertAudit(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	deploy := store.AuditRow{At: w.now, ProjectID: &sc.project.ID, Action: audit.ActionCatalogDeploy, Detail: map[string]any{"name": "secret-service"}}
	record(deploy)
	deploy.Via = audit.ViaMCP
	record(deploy)
	record(store.AuditRow{At: w.now, Action: audit.ActionEnrollApprove})
	record(store.AuditRow{At: w.now, Action: audit.ActionProbe, ProjectID: &sc.project.ID})
	record(store.AuditRow{At: w.now, Action: audit.ActionCatalogRollback, ProjectID: &sc.project.ID, Decision: audit.DecisionDenied, ErrorCode: &code})
	record(store.AuditRow{At: w.now, Action: "something.new"})
	record(store.AuditRow{At: w.now.AddDate(0, 0, -29), Action: audit.ActionSignIn})
	record(store.AuditRow{At: w.now.AddDate(0, 0, -30), Action: audit.ActionSignIn})

	days := func(token string) string {
		t.Helper()
		before := len(w.mem.AllAudits())
		status, env := w.do(token, http.MethodGet, "/v1/me/activity", "")
		if status != http.StatusOK || len(w.mem.AllAudits()) != before {
			t.Fatalf("activity %d", status)
		}
		raw, err := json.Marshal(env.Payload.(map[string]any)["days"])
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	tok := w.token(admin.ID)
	project := `,"project":{"id":"` + sc.project.ID.String() + `","name":"Proj"}`
	with := func(project string) string {
		return `[{"day":"2026-10-13","events":[{"count":2,"kind":"deploy"` + project + `,"via":["console","mcp"]},` +
			`{"count":1,"kind":"host_approved","via":["console"]},{"count":1,"kind":"other","via":["console"]}]},` +
			`{"day":"2026-09-14","events":[{"count":1,"kind":"signed_in","via":["console"]}]}]`
	}
	if got := days(tok); got != with(project) {
		t.Fatalf("got  %s\nwant %s", got, with(project))
	}
	if got := days(w.token(owner.ID)); got != "[]" {
		t.Fatalf("somebody else sees %s", got)
	}
	// Who left the project keeps the line, without the name.
	if _, err := w.mem.RemoveMember(ctx, sc.project.ID, admin.ID, admin.ID); err != nil {
		t.Fatal(err)
	}
	if got := days(tok); got != with("") {
		t.Fatalf("after leaving: %s", got)
	}
}

// TestProviderSignInKeepsEdits is acceptance 4 on the sign-in path.
func TestProviderSignInKeepsEdits(t *testing.T) {
	w := newWorld(t)
	alex := w.user("alex@ex.com", "Alex")
	tok := w.token(alex.ID)
	signIn := func(name, picture string) {
		t.Helper()
		if _, err := w.mem.RecordSignIn(context.Background(), alex.ID, account.Identity{Provider: "google", Subject: "alex@ex.com", Email: "alex@ex.com", Name: name, Picture: picture, EmailVerified: true}, w.now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	signIn("Alex G", "https://pic.example/1")
	if name, avatar := ownUser(t, w, tok); name != "Alex G" || avatar != "https://pic.example/1" {
		t.Fatalf("never edited: %q %q", name, avatar)
	}
	w.do(tok, http.MethodPut, "/v1/me/profile", `{"name":"Lex"}`)
	signIn("Alex G", "https://pic.example/2")
	if name, avatar := ownUser(t, w, tok); name != "Lex" || avatar != "https://pic.example/2" {
		t.Fatalf("name edited: %q %q", name, avatar)
	}
	w.do(tok, http.MethodDelete, "/v1/me/avatar", "")
	signIn("Alex G", "https://pic.example/3")
	if name, avatar := ownUser(t, w, tok); name != "Lex" || avatar != "" {
		t.Fatalf("picture removed: %q %q", name, avatar)
	}
}
