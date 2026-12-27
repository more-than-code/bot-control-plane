package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/owner"
)

// The Users page (api-v1 v1.98, docs/spec-users-page.md).

func TestUserList(t *testing.T) {
	w := newWorld(t)
	logs := &bytes.Buffer{}
	w.srv.Log = slog.New(slog.NewTextHandler(logs, nil))
	alex, mira := w.user("alex@ex.com", "Alex"), w.user("mira@ex.com", "")
	alexTok, miraTok := w.token(alex.ID), w.token(mira.ID)
	setOwner := func(id uuid.UUID) {
		t.Helper()
		if err := w.mem.SetServerOwner(uuid.Nil); err != nil {
			t.Fatal(err)
		}
		if err := w.mem.SetServerOwner(id); err != nil {
			t.Fatal(err)
		}
	}
	// refused is the answer of an address that does not exist, word for word.
	refused := func(what, tok string) {
		t.Helper()
		_, _, unknown := mustCall(t, w, tok, http.MethodGet, "/v1/no-such-route", "")
		status, env, raw := mustCall(t, w, tok, http.MethodGet, "/v1/users", "")
		if status != http.StatusNotFound || env.Code != owner.CodeNotOwner || raw != unknown {
			t.Fatalf("%s: %d %s, want %s", what, status, raw, unknown)
		}
		_, env = w.do(tok, http.MethodGet, "/v1/me", "")
		if _, has := payloadMap(env)["owner"]; has {
			t.Fatalf("%s: /v1/me says owner", what)
		}
	}
	list := func(tok string) (map[string]any, []any) {
		t.Helper()
		status, env := w.do(tok, http.MethodGet, "/v1/users", "")
		got := payloadMap(env)
		users, _ := got["users"].([]any)
		if status != http.StatusOK || len(got) != 2 {
			t.Fatalf("list %d %v", status, got)
		}
		_, env = w.do(tok, http.MethodGet, "/v1/me", "")
		if payloadMap(env)["owner"] != true {
			t.Fatal("/v1/me does not say owner")
		}
		return got, users
	}

	refused("no owner set", alexTok) // Alex owns an organization, as everyone does
	setOwner(alex.ID)
	refused("someone else", miraTok)
	if status, _ := w.do("", http.MethodGet, "/v1/users", ""); status != http.StatusUnauthorized {
		t.Fatalf("signed out %d", status)
	}
	for _, id := range []uuid.UUID{alex.ID, mira.ID} {
		if status, env := w.do(tokenKind(t, w, id, store.KindDelegated), http.MethodGet, "/v1/users", ""); status != http.StatusForbidden || env.Code != "forbidden" {
			t.Fatalf("an agent session %d %s", status, env.Code)
		}
	}

	got, users := list(alexTok)
	if got["total"] != float64(2) || len(users) != 2 {
		t.Fatalf("list %v", got)
	}
	for _, raw := range users {
		row, _ := raw.(map[string]any)
		isAlex := row["id"] == alex.ID.String()
		email, name := mira.Email, ""
		if isAlex {
			email, name = alex.Email, "Alex"
		}
		if len(row) != 10 || row["email"] != email || row["name"] != name || row["owner"] != isAlex || row["you"] != isAlex ||
			row["verified"] != true || row["blocked"] != false || row["joined_at"] == nil || row["last_used_at"] == nil {
			t.Fatalf("row %v", row)
		}
	}
	if out := logs.String(); !strings.Contains(out, `msg="users listed" found=2`) || strings.Contains(out, "@ex.com") || strings.Contains(out, mira.ID.String()) {
		t.Fatalf("log %s", out)
	}

	// The ownership moves on the next request.
	setOwner(mira.ID)
	refused("the owner before", alexTok)
	list(miraTok)
}

func TestUserListNewest(t *testing.T) {
	w := newWorld(t)
	first := w.user("first@ex.com", "First")
	tok := w.token(first.ID)
	if err := w.mem.SetServerOwner(first.ID); err != nil {
		t.Fatal(err)
	}
	start := w.now
	for i := range owner.ListMax {
		w.now = start.Add(time.Duration(i+1) * time.Millisecond)
		w.user(fmt.Sprintf("u%d@ex.com", i), "")
	}
	status, env := w.do(tok, http.MethodGet, "/v1/users", "")
	got := payloadMap(env)
	users, _ := got["users"].([]any)
	if status != http.StatusOK || len(users) != owner.ListMax || got["total"] != float64(owner.ListMax+1) {
		t.Fatalf("%d: %d of %v", status, len(users), got["total"])
	}
	if top, _ := users[0].(map[string]any); top["email"] != fmt.Sprintf("u%d@ex.com", owner.ListMax-1) {
		t.Fatalf("first row %v", top)
	}
}

type ownerDown struct{ store.Store }

func (ownerDown) IsServerOwner(context.Context, uuid.UUID) (bool, error) {
	return true, errors.New("down")
}

// An owner that cannot be read is nobody's list.
func TestUserListOwnerUnread(t *testing.T) {
	w := newWorld(t)
	tok := w.token(w.user("alex@ex.com", "Alex").ID)
	w.srv.Store = ownerDown{w.mem}
	if status, env := w.do(tok, http.MethodGet, "/v1/users", ""); status != http.StatusInternalServerError || env.Payload != nil {
		t.Fatalf("%d %v", status, env)
	}
}
