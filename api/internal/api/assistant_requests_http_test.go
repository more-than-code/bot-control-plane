package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The bigger jobs (api-v1 v1.157, docs/spec-assistant-requests.md). The numbers
// are those of its acceptance list.

// requestWorld is an actionWorld whose project has the databases "shop" and
// "archive", a verified domain in its organization, and a second host.
type requestWorld struct {
	*actionWorld
	org, domain string
	shop        store.Database
	backup      uuid.UUID
	spare       store.Host
}

func newRequestWorld(t *testing.T) *requestWorld {
	t.Helper()
	rw := &requestWorld{actionWorld: newActionWorld(t, "on")}
	ctx, org := t.Context(), rw.sc.project.OrgID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	rw.org = org.String()
	rw.srv.ConsoleOrigin, rw.srv.EnrollApproval = testConsoleOrigin, true
	variables := assistantVariables()
	variables[limits.AssistantPersonChanges] = "90"
	setLimits(t, rw.srv, variables)
	putEnv(t, rw.world, rw.tok, rw.project, "db", "URL="+testSaved+"\n")
	putEnv(t, rw.world, rw.tok, rw.project, "readers", "URL="+testSaved+"\n")
	rw.shop = rw.database(t, "shop")
	rw.database(t, "archive")
	rw.backup = rw.stored(t, rw.shop)
	d, err := rw.mem.CreateOrgDomain(ctx, org, "example.com", strings.Repeat("t", 43), rw.person.ID, rw.now)
	must(err)
	_, err = rw.mem.MarkDomainVerified(ctx, org, d.ID, rw.now)
	must(err)
	rw.domain = d.ID.String()
	_, join, _ := secret.NewToken()
	_, err = rw.mem.CreateJoinToken(ctx, org, join, nil, &store.TokenGrant{ProjectID: rw.sc.project.ID, Level: "deploy"}, rw.person.ID, rw.now.Add(time.Hour), rw.now)
	must(err)
	_, cred, _ := secret.NewToken()
	rw.spare, err = rw.mem.ConsumeJoinToken(ctx, join, store.EnrollInput{Name: "azure1", OS: "linux", Arch: "amd64", AlwaysOn: true, AgentVersion: "0.2.26"}, uuid.New(), cred, rw.now)
	must(err)
	return rw
}

func (rw *requestWorld) database(t *testing.T, name string) store.Database {
	t.Helper()
	db, _, err := rw.mem.PutDatabase(t.Context(), store.Database{
		ID: uuid.New(), ProjectID: rw.sc.project.ID, Name: name,
		DatabaseSettings: store.DatabaseSettings{HostID: rw.sc.host.ID, URLSet: "db", URLKey: "URL", ReadURLSet: "readers", ReadURLKey: "URL", Network: store.DatabaseNetworkHost,
			Schemas: []string{"public"}, Schedule: schedule.Rule{Every: schedule.Daily, At: 180}, KeepHourlyDays: 2, KeepDailyDays: 31, Test: store.TestWeekly},
		CreatedBy: rw.person.ID, UpdatedBy: rw.person.ID, CreatedAt: rw.now, UpdatedAt: rw.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// stored is a good backup of db.
func (rw *requestWorld) stored(t *testing.T, db store.Database) uuid.UUID {
	t.Helper()
	ctx, id := t.Context(), uuid.New()
	err := errors.Join(
		rw.mem.QueueRun(ctx, store.DatabaseRun{ID: id, DatabaseID: db.ID, Kind: store.RunBackup, Trigger: store.RunBySchedule, State: store.RunQueued, CreatedAt: rw.now}),
		rw.mem.StartRun(ctx, id, rw.sc.host.ID, store.RunStart{StartedAt: &rw.now, ObjectKey: "x"}),
		rw.mem.FinishRun(ctx, id, store.RunFinish{Bytes: 5000}, rw.now))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// machine is a server that waits, and its code.
func (rw *requestWorld) machine(t *testing.T, code string) {
	t.Helper()
	_, hash, _ := secret.NewToken()
	at := rw.srv.now()
	if _, _, err := rw.mem.OpenEnrollRequest(t.Context(), store.EnrollRequest{ID: uuid.New(), Hash: hash, UserCode: code, Hostname: "arm",
		OS: "linux", Arch: "arm64", AgentVersion: "0.2.26", RemoteAddr: "192.0.2.1", CreatedAt: at, ExpiresAt: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

func (rw *requestWorld) refused(t *testing.T, turn *assistantTurn, tool, input string, want error) {
	t.Helper()
	if _, err := rw.use(t, turn, tool, input); !errors.Is(err, want) {
		t.Errorf("%s %s: %v, want %v", tool, input, err, want)
	}
}

// inOrg is the input of a tool about the organization.
func (rw *requestWorld) inOrg(more string) string { return `{"org_id":"` + rw.org + `",` + more + `}` }

func (rw *requestWorld) state(t *testing.T, a store.AssistantAction) assistantActionView {
	t.Helper()
	got, err := rw.mem.GetAssistantAction(t.Context(), rw.person.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return rw.srv.actionView(t.Context(), rw.srv.settledAction(t.Context(), got))
}

// request is the state of a's request, whatever its card says.
func (rw *requestWorld) request(t *testing.T, a store.AssistantAction) string {
	t.Helper()
	req, err := rw.srv.assistantRequest(t.Context(), a.RequestType, a.PlanHash)
	if err != nil {
		t.Fatal(err)
	}
	return req.StateAt(rw.srv.now())
}

var requestRoutes = map[string]string{
	changeSetup: "setup-requests", changeDatabaseSetup: "database-requests", changeDatabaseRestore: "database-requests", changeDatabaseMove: "database-requests",
	changeVolumeCopy: "volume-copy-requests", changeHostApproval: "host-approval-requests", changeHostRemoval: "removal-requests",
}

func (rw *requestWorld) answer(t *testing.T, a store.AssistantAction, what, body string) string {
	t.Helper()
	_, env, raw := pkCall(t, rw.world, rw.tok, http.MethodPost, "/v1/"+requestRoutes[a.Kind]+"/"+requestHandle(a.PlanHash)+"/"+what, body)
	if env.Code != "ok" {
		t.Fatalf("%s: %s", what, raw)
	}
	return raw
}

// Acceptance 1 and 2.
func TestAssistantMakesRequests(t *testing.T) {
	rw := newRequestWorld(t)
	rw.machine(t, "BCDF-GHJK")
	rw.turn.typed = []string{"The server says bcdfghjk. Its address is in db.URL."}
	host, shop := rw.host, rw.setup(`"database":"shop"`)
	for _, c := range []struct {
		tool, input, kind, entry, level string
		rows                            []string
	}{
		{"request_setup", rw.inOrg(`"projects":[{"name":"Tutored Ops","domain":"ops"}],"host_ids":["` + host + `"],"access":"deploy","domain_id":"` + rw.domain + `"`),
			changeSetup, "Tutored Ops", levelOrdinary, []string{"new_project:  > Tutored Ops", "access:pi4:  > deploy", "domain:  > ops.example.com"}},
		{"request_setup", rw.inOrg(`"projects":[{"name":"One","domain":"one"},{"id":"` + rw.project + `"}],"host_ids":["` + host + `","` + rw.spare.ID.String() + `"],"access":"metrics","domain_id":"` + rw.domain + `"`),
			changeSetup, "One, Proj", levelOrdinary, []string{"new_project:  > One", "project:  > Proj", "access:pi4, One:  > metrics", "access:azure1, One:  > metrics", "domain:One:  > one.example.com"}},
		{"request_database_setup", rw.setup(`"database":"new","host_id":"` + host + `","address_setting":"db.URL","network":"host","schemas":["public"],"schedule":{"every":"weekly","at":"03:30","day":"monday"}`),
			changeDatabaseSetup, "new", levelOrdinary, []string{"new_database:  > new", "address_setting:  > db.URL", "host:  > pi4", "keep_daily_days:  > 31", "keep_hourly_days:  > 2", "network:  > host",
				"schedule:  > weekly monday 03:30 UTC", "schemas:  > public", "test:  > weekly"}},
		{"request_database_restore", shop, changeDatabaseRestore, "shop", levelHighest, []string{"backup:  > " + rw.now.UTC().Format("2006-01-02 15:04") + " UTC", "from:  > shop", "to:  > shop"}},
		{"request_database_move", rw.setup(`"database":"archive","from_database":"shop","mode":"rehearsal"`), changeDatabaseMove, "archive", levelInterrupts, []string{"from:  > shop", "to:  > archive", "mode:  > rehearsal"}},
		{"request_database_move", rw.setup(`"database":"archive","from_database":"shop","mode":"final"`), changeDatabaseMove, "archive", levelHighest, []string{"from:  > shop", "to:  > archive", "mode:  > final"}},
		{"request_host_approval", rw.inOrg(`"codes":["BCDF-GHJK"],"projects":[{"id":"` + rw.project + `"}],"access":"deploy"`), changeHostApproval, "1", levelOrdinary, []string{"servers:  > 1", "access_of:Proj:  > deploy"}},
	} {
		before := stored(rw.mem)
		a := rw.card(t, c.tool, c.input)
		if a.Kind != c.kind || a.Entry != c.entry || a.Level != c.level || a.State != store.ActionOpen || !slices.Equal(rw.rows(t, a), c.rows) {
			t.Errorf("%s: %s of %s, %s, %s:\n%s", c.tool, a.Kind, a.Entry, a.Level, a.State, strings.Join(rw.rows(t, a), "\n"))
		}
		if before == stored(rw.mem) {
			t.Errorf("%s: no request", c.tool)
		}
		view := rw.state(t, a)
		handle := requestHandle(a.PlanHash)
		if view.State != store.ActionOpen || view.Review == nil || *view.Review != assistantRequestKinds[c.kind].page+handle || view.Org == "" || view.Passkey {
			t.Errorf("%s: the card %+v", c.tool, view)
		}
		if one := c.entry != "Tutored Ops" && c.entry != "One, Proj" && c.kind != changeHostApproval; one != (view.ProjectID != nil) || one != (view.Project != "") {
			t.Errorf("%s: project %v %q", c.tool, view.ProjectID, view.Project)
		}
		_, env, raw := pkCall(t, rw.world, rw.tok, http.MethodGet, "/v1/"+requestRoutes[c.kind]+"/"+handle+"/page", "")
		page := objectPayload(t, env)
		if page["via"] != "assistant" || page["reason"] != "" {
			t.Errorf("%s: the page says %v %q in %s", c.tool, page["via"], page["reason"], raw)
		}
		if strings.Contains(string(a.Changes), handle) || strings.Contains(rw.log.String(), handle) {
			t.Errorf("%s: the handle is kept or logged", c.tool)
		}
		for _, row := range rw.mem.AllAudits() {
			if detail, _ := json.Marshal(row.Detail); strings.Contains(string(detail), handle) {
				t.Errorf("%s: the trail has the handle: %s", c.tool, detail)
			}
		}
	}
	if rw.tasks.count() != 2 {
		t.Errorf("%d tasks", rw.tasks.count())
	}
}

func TestAssistantAsksToRemoveHosts(t *testing.T) {
	rw := newRequestWorld(t)
	at := rw.now.Add(time.Hour)
	rw.srv.Now = func() time.Time { return at }
	a := rw.card(t, "request_host_removal", rw.inOrg(`"host_ids":["`+rw.spare.ID.String()+`"]`))
	if a.Kind != changeHostRemoval || a.Entry != "1" || a.Level != levelHighest || !slices.Equal(rw.rows(t, a), []string{"host:  > azure1"}) || rw.state(t, a).ProjectID != nil {
		t.Errorf("%+v %s", a, a.Changes)
	}
	if h, err := rw.mem.GetHost(t.Context(), rw.spare.ID); err != nil || h.RevokedAt != nil {
		t.Errorf("removed: %v", err)
	}
}

// turnOn is a turn of a person of another fixture's world.
func turnOn(t *testing.T, w *world, u store.User, tok string) (*assistantTurn, context.Context) {
	t.Helper()
	sess, user, err := w.srv.Auth.Authenticate(t.Context(), tok)
	if err != nil {
		t.Fatal(err)
	}
	turn := &assistantTurn{s: w.srv, p: principal{User: user, Session: sess}, chat: uuid.New(), mayPrepare: true}
	if err := w.mem.StartAssistantChat(t.Context(), u.ID, turn.chat, "chat", w.now); err != nil {
		t.Fatal(err)
	}
	return turn, (&assistantWorld{reportWorld: &reportWorld{pkWorld: &pkWorld{world: w}}}).as(t.Context(), turn.p)
}

func TestAssistantAsksToCopyVolumes(t *testing.T) {
	f := newVCFixture(t)
	turn, ctx := turnOn(t, f.world, f.owner, f.tok)
	in := assistantInput{ProjectID: f.sc.project.ID.String(), Entry: "web", Volume: "data", FromHostID: f.old.host.ID.String(), ToHostID: f.new.host.ID.String()}
	for mode, level := range map[string]string{store.VolumeCopyRehearsal: levelOrdinary, store.VolumeCopyFinal: levelHighest} {
		in.Mode, turn.prepared = mode, false
		if _, err := turn.requestVolumeCopy(ctx, in); err != nil {
			t.Fatal(err)
		}
		a, err := f.mem.OpenAssistantRequest(t.Context(), f.owner.ID, turn.chat, f.at)
		if err != nil {
			t.Fatal(err)
		}
		want := `[{"field":"volume","to":"data"},{"field":"to_volume","to":"data"},{"field":"from_host","to":"pi4"},{"field":"to_host","to":"azure1"},{"field":"mode","to":"` + mode + `"}]`
		if a.Kind != changeVolumeCopy || a.Level != level || string(a.Changes) != want {
			t.Errorf("%s: %s %s", mode, a.Level, a.Changes)
		}
	}
	in.ToVolume, turn.prepared = "da\u202eta", false
	if _, err := turn.requestVolumeCopy(ctx, in); !errors.Is(err, errAssistantName) {
		t.Errorf("a name that turns the text around: %v", err)
	}
}

// Acceptance 3: the routes that answer a request refuse the assistant.
func TestAssistantCannotAnswerARequest(t *testing.T) {
	rw := newRequestWorld(t)
	for _, name := range []string{"setup-requests", "database-requests", "volume-copy-requests", "host-approval-requests", "removal-requests"} {
		for _, what := range []string{"POST /v1/" + name + "/{request_id}/approve", "POST /v1/" + name + "/{request_id}/decline", "GET /v1/" + name + "/{request_id}/page"} {
			if _, _, err := rw.turn.dispatch(rw.as(t.Context(), rw.turn.p), "", what, nil, nil, nil); !errors.Is(err, errAssistantDenied) {
				t.Errorf("%s: %v", what, err)
			}
		}
	}
	// It can't read a request either: the ids are not its own to know.
	a := rw.card(t, "request_database_restore", rw.setup(`"database":"shop"`))
	if err := rw.turn.read(rw.as(t.Context(), rw.turn.p), "GET /v1/database-requests/{request_id}", map[string]string{"request_id": requestHandle(a.PlanHash)}, nil, nil, &struct{}{}); err == nil {
		t.Error("the assistant read a request by its handle")
	}
}

// Acceptance 4.
func TestAssistantRequestsNeedTheRole(t *testing.T) {
	rw := newRequestWorld(t)
	before := stored(rw.mem)
	project, org := []string{"request_database_restore", "prepare_backup"}, rw.inOrg(`"projects":[{"name":"New"}]`)
	for _, tool := range project {
		viewer := rw.turnOf(t, rw.viewer)
		viewer.mayPrepare = true
		rw.refused(t, viewer, tool, rw.setup(`"database":"shop"`), errAssistantRole)
	}
	// An admin of the project who is no admin of the organization.
	member := rw.turnOf(t, rw.member)
	member.mayPrepare = true
	if _, err := rw.use(t, member, "request_setup", org); err == nil || strings.Contains(err.Error(), "ends") {
		t.Errorf("a project's admin: %v", err)
	}
	if got := stored(rw.mem); strings.Contains(got, "New") || len(got) != len(before) && strings.Contains(got, "RequestType:setup") {
		t.Error("a request was kept")
	}
}

// Acceptance 5.
func TestAssistantTakesOnlyWhatThePersonTyped(t *testing.T) {
	rw := newRequestWorld(t)
	rw.machine(t, "BCDF-GHJK")
	approval, database := rw.inOrg(`"codes":["BCDF-GHJK"]`), rw.setup(`"database":"new","host_id":"`+rw.host+`","address_setting":"db.URL","network":"host","schemas":["public"]`)
	for _, typed := range [][]string{nil, {"BCDF-GHJ and db.UR"}, {"xBCDF-GHJKx db.URL_2 mydb.URL"}, {"db URL, BCDF GHJK"}, {"BCDF-GHJL"}} {
		rw.turn.typed = typed
		rw.refused(t, rw.turn, "request_host_approval", approval, errAssistantCode)
		rw.refused(t, rw.turn, "request_database_setup", database, errAssistantSource)
	}
	rw.turn.typed = []string{"postgres://app:pw@db/x"}
	rw.refused(t, rw.turn, "request_database_setup", strings.Replace(database, "db.URL", "postgres://app:pw@db/x", 1), errAssistantSource)
	// Said nothing at all: the model is told to ask.
	rw.refused(t, rw.turn, "request_database_setup", strings.Replace(database, `"address_setting":"db.URL",`, "", 1), errAssistantSource)
	for _, typed := range []string{"It is bcdf-ghjk", "Codes: BCDFGHJK, thanks"} {
		rw.turn.typed = []string{"Hello", typed}
		if !rw.turn.typedCode("BCDF-GHJK") {
			t.Errorf("%q is not seen", typed)
		}
	}
	for _, typed := range []string{"Use db.URL.", "`db.URL`", "设置是db.URL，谢谢"} {
		rw.turn.typed = []string{typed}
		if !rw.turn.typedSetting("db.URL") {
			t.Errorf("%q is not seen", typed)
		}
	}
}

// What counts as typed is read from the chat: not the assistant's words, not a
// note of the program, not a tool's result.
func TestAssistantTypedWordsOfAChat(t *testing.T) {
	rw := newRequestWorld(t)
	now, action := time.Now(), uuid.New()
	if err := rw.mem.SaveAssistantTurn(t.Context(), rw.person.ID, rw.turn.chat, uuid.Nil, []store.AssistantMessage{
		{TurnID: uuid.New(), Role: store.AssistantRoleUser, Text: "typed-words", Parts: json.RawMessage("[]"), CreatedAt: now},
		{TurnID: uuid.New(), Role: store.AssistantRoleAgent, Text: "own-words", Parts: json.RawMessage("[]"), CreatedAt: now.Add(1)},
		{TurnID: uuid.New(), Role: store.AssistantRoleUser, Text: "note-words", FollowUp: &action, Parts: json.RawMessage("[]"), CreatedAt: now.Add(2)},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.turn.history(t.Context(), assistantTurnBody{}); err != nil || !slices.Equal(rw.turn.typed, []string{"typed-words"}) {
		t.Errorf("%v %v", rw.turn.typed, err)
	}
}

// Acceptance 6.
func TestAssistantFollowUpsCannotAsk(t *testing.T) {
	rw := newRequestWorld(t)
	restart, restore := rw.input("web", ""), rw.setup(`"database":"shop"`)
	stopped := store.AssistantAction{ProjectID: rw.sc.project.ID, Entry: "web", HostID: &rw.sc.host.ID, Kind: changeStop, PlanTable: "image_confirmations"}
	next := func(a store.AssistantAction) *assistantTurn {
		turn := *rw.turn
		turn.followUp, turn.prepared, turn.typed = &a, false, []string{"db.URL BCDF-GHJK"}
		return &turn
	}
	for tool, input := range map[string]string{
		"request_database_restore": restore, "prepare_backup": restore, "prepare_take_back": `{}`,
		"request_setup": rw.inOrg(`"projects":[{"name":"New"}]`), "request_host_approval": rw.inOrg(`"codes":["BCDF-GHJK"]`),
		"request_database_setup": rw.setup(`"database":"shop","test":"off"`), "request_host_removal": rw.inOrg(`"host_ids":["` + rw.host + `"]`),
		"request_database_move": rw.setup(`"database":"archive","from_database":"shop","mode":"final"`),
		"request_volume_copy":   rw.input("web", `,"volume":"data","from_host_id":"`+rw.host+`","to_host_id":"`+rw.host+`","mode":"final"`),
	} {
		rw.refused(t, next(stopped), tool, strings.Replace(input, `"host_id":"`+rw.host+`",`, "", 1), errAssistantTyped)
	}
	// Beside an open request no card at all, and the request stays.
	a := rw.card(t, "request_database_restore", restore)
	rw.refused(t, next(stopped), "prepare_restart", restart, errAssistantTyped)
	if rw.request(t, a) != store.RequestPending || rw.state(t, a).State != store.ActionOpen {
		t.Error("a follow-up ended the request")
	}
	if status, _, _, raw := rw.press(t, rw.tok, "cancel", a.ID); status != http.StatusNoContent {
		t.Fatal(raw)
	}
	rw.refused(t, next(a), "prepare_restart", restart, errAssistantTyped)
	if _, err := rw.use(t, next(stopped), "prepare_restart", restart); err != nil {
		t.Errorf("after the request ended: %v", err)
	}
}

// Acceptance 7, one after the other.
func TestAssistantOneRequestAtATime(t *testing.T) {
	rw := newRequestWorld(t)
	restore := rw.setup(`"database":"shop"`)
	first := rw.card(t, "request_database_restore", restore)
	second := rw.card(t, "request_setup", rw.inOrg(`"projects":[{"name":"New"}]`))
	if rw.request(t, first) != store.RequestWithdrawn || rw.state(t, first).State != store.ActionWithdrawn || rw.request(t, second) != store.RequestPending {
		t.Error("the second card left the first request")
	}
	// A plan does the same, and a card that cannot be made leaves it.
	rw.turn.prepared = false
	rw.refused(t, rw.turn, "prepare_stop", rw.input("none", ""), errAssistantMissing)
	if rw.request(t, second) != store.RequestPending {
		t.Error("a refused card ended the request")
	}
	plan := rw.card(t, "prepare_stop", rw.input("web", ""))
	if rw.request(t, second) != store.RequestWithdrawn || rw.state(t, plan).State != store.ActionWaiting {
		t.Error("a plan left the request")
	}
	// Cancel takes the request back, and an answered one is not touched.
	third := rw.card(t, "request_setup", rw.inOrg(`"projects":[{"name":"New"}]`))
	if status, _, _, raw := rw.press(t, rw.tok, "cancel", third.ID); status != http.StatusNoContent || rw.request(t, third) != store.RequestWithdrawn || rw.state(t, third).State != store.ActionCancelled {
		t.Errorf("cancel: %d %s", status, raw)
	}
	fourth := rw.card(t, "request_setup", rw.inOrg(`"projects":[{"name":"New"}]`))
	rw.answer(t, fourth, "approve", `{}`)
	if status, _, v, _ := rw.press(t, rw.tok, "cancel", fourth.ID); status != http.StatusConflict || v.State != store.ActionDone || v.Outcome != outcomeApproved {
		t.Errorf("cancel after the approval: %d %+v", status, v)
	}
	fifth := rw.card(t, "request_database_restore", restore)
	rw.answer(t, fifth, "decline", "")
	if v := rw.state(t, fifth); v.State != store.ActionCancelled {
		t.Errorf("declined: %+v", v)
	}
	sixth := rw.card(t, "request_database_restore", restore)
	if got := rw.state(t, fourth); got.State != store.ActionDone || rw.request(t, fourth) != store.RequestApproved {
		t.Errorf("an approved one: %+v", got)
	}
	at := rw.srv.now().Add(store.DatabaseRequestTTL)
	rw.srv.Now = func() time.Time { return at }
	if v := rw.state(t, sixth); v.State != actionExpired || v.Review != nil {
		t.Errorf("past its time: %+v", v)
	}
}

// Acceptance 7, while the approval of a setup or a removal runs.
func TestAssistantCannotStopAnApproval(t *testing.T) {
	rw := newRequestWorld(t)
	at := rw.now.Add(time.Hour)
	rw.srv.Now = func() time.Time { return at }
	rw.tok = rw.tokenKindAt(t, at)
	restore := rw.setup(`"database":"shop"`)
	for _, c := range []struct {
		tool, input string
		runs        *setupRuns
	}{
		{"request_setup", rw.inOrg(`"projects":[{"name":"New"}]`), &rw.srv.setupRuns},
		{"request_host_removal", rw.inOrg(`"host_ids":["` + rw.spare.ID.String() + `"]`), &rw.srv.removalRuns},
	} {
		a := rw.card(t, c.tool, c.input)
		back := rw.card(t, "prepare_take_back", `{}`)
		if !c.runs.begin(a.PlanHash) {
			t.Fatal("begin")
		}
		rw.turn.prepared = false
		before := len(rw.openRequests(t))
		rw.refused(t, rw.turn, "request_database_restore", restore, errAssistantAnswering)
		if got := len(rw.openRequests(t)); got != before {
			t.Errorf("%s: %d open requests, want %d: the new one stayed", c.tool, got, before)
		}
		if status, _, v, raw := rw.press(t, rw.tok, "cancel", a.ID); status != http.StatusConflict || v.State != store.ActionOpen {
			t.Errorf("%s: cancel %d %s", c.tool, status, raw)
		}
		if v := rw.wantDone(t, back.ID, store.ActionFailed, outcomeRefused); v.Detail != msgSetupRunning && v.Detail != msgRemovalRunning {
			t.Errorf("%s: detail %q", c.tool, v.Detail)
		}
		if rw.request(t, a) != store.RequestPending || rw.state(t, a).State != store.ActionOpen {
			t.Errorf("%s: the request ended", c.tool)
		}
		c.runs.end(a.PlanHash)
	}
}

func (rw *requestWorld) tokenKindAt(t *testing.T, at time.Time) string {
	t.Helper()
	plain, hash, _ := secret.NewToken()
	if _, err := rw.mem.CreateSession(t.Context(), rw.person.ID, hash, "console", at.Add(time.Hour), at); err != nil {
		t.Fatal(err)
	}
	return plain
}

func (rw *requestWorld) openRequests(t *testing.T) []any {
	t.Helper()
	_, env, raw := pkCall(t, rw.world, rw.tok, http.MethodGet, "/v1/me/requests", "")
	if env.Code != "ok" {
		t.Fatal(raw)
	}
	return objectPayload(t, env)["items"].([]any)
}

// Steps of a setup that ran before are named wherever it is taken back.
func TestAssistantNamesTheStepsThatRan(t *testing.T) {
	rw := newRequestWorld(t)
	want := stepsRanBefore + store.StepCreateProject
	halfway := func() store.AssistantAction {
		a := rw.card(t, "request_setup", rw.inOrg(`"projects":[{"name":"New"}],"host_ids":["`+rw.host+`"],"access":"deploy"`))
		req, err := rw.mem.GetSetupRequest(t.Context(), a.PlanHash)
		if err != nil {
			t.Fatal(err)
		}
		req.Steps[0].State = store.StepDone
		if err := rw.mem.SaveSetupRequest(t.Context(), a.PlanHash, rw.person.ID, req.Projects, req.Steps, false, rw.now); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := halfway()
	back := rw.card(t, "prepare_take_back", `{}`)
	if v := rw.wantDone(t, back.ID, store.ActionDone, outcomeSucceeded); v.Detail != want {
		t.Errorf("take back: %q", v.Detail)
	}
	if rw.request(t, a) != store.RequestWithdrawn || rw.state(t, a).State != store.ActionWithdrawn {
		t.Error("not taken back")
	}
	a = halfway()
	rw.press(t, rw.tok, "cancel", a.ID)
	b := halfway()
	rw.card(t, "prepare_stop", rw.input("web", ""))
	for _, x := range []store.AssistantAction{a, b} {
		got, _ := rw.mem.GetAssistantAction(t.Context(), rw.person.ID, x.ID)
		note := rw.srv.actionNotes(actionNote(x.ID), map[uuid.UUID]store.AssistantAction{x.ID: got})
		if got.Detail != want || strings.Contains(note, "Nothing has changed") || !strings.Contains(note, store.StepCreateProject) {
			t.Errorf("%q %q", got.Detail, note)
		}
	}
}

// Acceptance 8.
func TestAssistantTakesBackOnlyItsOwn(t *testing.T) {
	rw := newRequestWorld(t)
	mcp := tokenKind(t, rw.world, rw.person.ID, store.KindDelegated)
	status, env, raw := pkCall(t, rw.world, mcp, http.MethodPost, "/v1/projects/"+rw.project+"/database-requests", `{"kind":"restore","name":"archive","run_id":"`+rw.backup.String()+`"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	id, _ := objectPayload(t, env)["request_id"].(string)
	if id == "" {
		t.Fatal(raw)
	}
	first := rw.turn
	other := rw.card(t, "request_setup", rw.inOrg(`"projects":[{"name":"New"}]`))
	rw.turn = rw.newTurn(t)
	rw.refused(t, rw.turn, "prepare_take_back", `{}`, errAssistantNoRequest)
	rw.card(t, "request_database_restore", rw.setup(`"database":"shop"`))
	hash, _ := requestHash(id, false)
	mine, err := rw.mem.GetDatabaseRequest(t.Context(), hash)
	if err != nil || mine.State != store.RequestPending || rw.request(t, other) != store.RequestPending {
		t.Errorf("%v %s", err, mine.State)
	}
	// Not taken back until Confirm, and cancelling the step leaves it.
	rw.turn = first
	back := rw.card(t, "prepare_take_back", `{}`)
	if v := rw.state(t, back); v.State != store.ActionWaiting || v.Review != nil || !slices.Equal(rw.rows(t, back), []string{"request:  > setup"}) {
		t.Errorf("%+v", v)
	}
	rw.press(t, rw.tok, "cancel", back.ID)
	if rw.request(t, other) != store.RequestPending || rw.state(t, other).State != store.ActionOpen {
		t.Error("cancelling the step ended the request")
	}
	// Answered while the step waited.
	back = rw.card(t, "prepare_take_back", `{}`)
	rw.answer(t, other, "approve", `{}`)
	if v := rw.wantDone(t, back.ID, store.ActionFailed, outcomeRefused); v.Detail != msgWithdrawAnswered {
		t.Errorf("%q", v.Detail)
	}
	// Ended by a newer request for the same database while the step waited.
	rw.card(t, "request_database_restore", rw.setup(`"database":"archive","backup_id":"`+rw.backup.String()+`"`))
	back = rw.card(t, "prepare_take_back", `{}`)
	status, env, _ = pkCall(t, rw.world, mcp, http.MethodPost, "/v1/projects/"+rw.project+"/database-requests", `{"kind":"restore","name":"archive","run_id":"`+rw.backup.String()+`"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	rw.wantDone(t, back.ID, store.ActionFailed, outcomeChanged)
}

// Acceptance 9.
func TestAssistantPreparesABackup(t *testing.T) {
	rw := newRequestWorld(t)
	runs := func() int {
		list, err := rw.mem.ListRuns(t.Context(), rw.shop.ID, store.RunBackup, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	input := rw.setup(`"database":"shop"`)
	a := rw.card(t, "prepare_backup", input)
	if v := rw.state(t, a); runs() != 1 || v.State != store.ActionWaiting || a.HostName != "pi4" || a.Kind != changeBackup {
		t.Fatalf("%d runs, %+v", runs(), v)
	}
	rw.wantDone(t, a.ID, store.ActionDone, outcomeQueued)
	if status, _, _, _ := rw.press(t, rw.tok, "confirm", a.ID); status != http.StatusConflict || runs() != 2 {
		t.Errorf("a second press: %d, %d runs", status, runs())
	}
	b := rw.card(t, "prepare_backup", input)
	rw.wantDone(t, b.ID, store.ActionFailed, outcomeBusy)

	c := rw.card(t, "prepare_backup", rw.setup(`"database":"archive"`))
	if err := rw.mem.RemoveDatabase(t.Context(), rw.sc.project.ID, "archive", rw.person.ID, rw.now); err != nil {
		t.Fatal(err)
	}
	next := rw.database(t, "archive")
	rw.wantDone(t, c.ID, store.ActionFailed, outcomeChanged)
	if list, _ := rw.mem.ListRuns(t.Context(), next.ID, "", 10); len(list) != 0 {
		t.Error("the other database was backed up")
	}
}

// Acceptance 10 and 11.
func TestAssistantRequestsAndTheSwitch(t *testing.T) {
	rw := newRequestWorld(t)
	a := rw.card(t, "request_setup", rw.inOrg(`"projects":[{"name":"New"}]`))
	if status, code, v, raw := rw.press(t, rw.tok, "confirm", a.ID); status != http.StatusConflict || code != "conflict" || v.State != store.ActionOpen || !strings.Contains(raw, msgActionOnPage) {
		t.Errorf("confirm: %d %s", status, raw)
	}
	back := rw.card(t, "prepare_take_back", `{}`)
	rw.srv.Assistant.actions = config.AssistantActionsOff
	if status, _, _, raw := rw.press(t, rw.tok, "confirm", back.ID); status != http.StatusForbidden {
		t.Errorf("off: %d %s", status, raw)
	}
	if slices.ContainsFunc(rw.newTurn(t).toolList(), func(name string) bool { return isPrepareTool(name) }) {
		t.Error("off: the tools are there")
	}
	rw.answer(t, a, "approve", `{}`)
	if v := rw.state(t, a); v.State != store.ActionDone || v.Outcome != outcomeApproved {
		t.Errorf("answered on the page: %+v", v)
	}
}

// Acceptance 11, on a protected project.
func TestAssistantStepsOnAProtectedProject(t *testing.T) {
	rw := newRequestWorld(t)
	addPasskey(t, rw.world, rw.tok, passkeytest.New(testConsoleOrigin), "Phone")
	if _, err := rw.mem.SetProjectProtected(t.Context(), rw.sc.project.ID, true, rw.now); err != nil {
		t.Fatal(err)
	}
	rw.tok = rw.token(rw.person.ID) // without a check
	input := rw.setup(`"database":"shop"`)
	a := rw.card(t, "prepare_backup", input)
	if rw.state(t, a).Passkey {
		t.Error("the card asks for a passkey")
	}
	rw.wantDone(t, a.ID, store.ActionDone, outcomeQueued)
	rw.card(t, "request_database_setup", rw.setup(`"database":"shop","test":"off"`))
	back := rw.card(t, "prepare_take_back", `{}`)
	if rw.state(t, back).Passkey {
		t.Error("the card asks for a passkey")
	}
	rw.wantDone(t, back.ID, store.ActionDone, outcomeSucceeded)
	for kind := range followUpKinds {
		if want := kind == changeBackup || kind == changeTakeBack; unprotectedKinds[kind] != want {
			t.Errorf("%s skips the guard: %v", kind, unprotectedKinds[kind])
		}
	}
}

// Acceptance 11a.
func TestAssistantChangesOneSettingOfADatabase(t *testing.T) {
	rw := newRequestWorld(t)
	for _, c := range []struct {
		more, level string
		change      func(*store.DatabaseSettings)
		rows        []string
	}{
		{`"schedule":{"at":"04:15"}`, levelOrdinary, func(d *store.DatabaseSettings) { d.Schedule.At = 255 }, []string{"schedule: daily 03:00 UTC > daily 04:15 UTC"}},
		{`"schedule":{"every":"hourly"}`, levelOrdinary, func(d *store.DatabaseSettings) { d.Schedule = schedule.Rule{Every: schedule.Hourly} }, []string{"schedule: daily 03:00 UTC > hourly"}},
		{`"schedule":{"every":"off"}`, levelInterrupts, func(d *store.DatabaseSettings) { d.Schedule = schedule.Rule{Every: schedule.Off} }, []string{"schedule: daily 03:00 UTC > off"}},
		{`"keep_daily_days":10`, levelInterrupts, func(d *store.DatabaseSettings) { d.KeepDailyDays = 10 }, []string{"keep_daily_days: 31 > 10"}},
		{`"schemas":["public","audit"],"test":"off"`, levelOrdinary, func(d *store.DatabaseSettings) { d.Schemas, d.Test = []string{"public", "audit"}, store.TestOff },
			[]string{"schemas: public > public, audit", "test: weekly > off"}},
		{`"host_id":"` + rw.spare.ID.String() + `"`, levelOrdinary, func(d *store.DatabaseSettings) { d.HostID = rw.spare.ID }, []string{"host: pi4 > azure1"}},
	} {
		a := rw.card(t, "request_database_setup", rw.setup(`"database":"shop",`+c.more))
		req, err := rw.mem.GetDatabaseRequest(t.Context(), a.PlanHash)
		if err != nil {
			t.Fatal(err)
		}
		want := rw.shop.DatabaseSettings
		c.change(&want)
		if !sameJSON(viewSettings(want), viewSettings(req.Settings)) || a.Level != c.level || !slices.Equal(rw.rows(t, a), c.rows) {
			t.Errorf("%s: %+v, %s %v", c.more, req.Settings, a.Level, rw.rows(t, a))
		}
	}
	rw.turn.prepared = false
	rw.refused(t, rw.turn, "request_database_setup", rw.setup(`"database":"shop","test":"weekly"`), errAssistantNothing)
	// A refusal does not tell the name of a setting that the person did not say.
	for _, set := range []string{"readers", "db"} {
		if err := rw.mem.DeleteEnvSet(t.Context(), rw.sc.project.ID, set); err != nil {
			t.Fatal(err)
		}
		_, err := rw.use(t, rw.turn, "request_database_setup", rw.setup(`"database":"shop","test":"off"`))
		if err == nil || !strings.Contains(err.Error(), "the setting with the database's address") || strings.Contains(err.Error(), ".URL") {
			t.Errorf("without %s: %v", set, err)
		}
	}
}

func TestAssistantReadsDatabasesAndDomains(t *testing.T) {
	rw := newRequestWorld(t)
	read := func(tool, input string, want ...string) {
		t.Helper()
		got, err := rw.use(t, rw.turn, tool, input)
		if err != nil {
			t.Fatal(tool, err)
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %s in %s", tool, w, got)
			}
		}
		for _, leak := range []string{"db.URL", "URL", "readers", testSaved, "tttt", "txt"} {
			if strings.Contains(got, leak) {
				t.Errorf("%s holds %s: %s", tool, leak, got)
			}
		}
	}
	read("list_databases", `{"project_id":"`+rw.project+`"}`, `"name":"shop"`, `"schedule":"daily 03:00 UTC"`, `"state":"succeeded"`, `"host":"pi4"`)
	read("list_org_domains", `{"org_id":"`+rw.org+`"}`, `"example.com"`, `"verified":true`, `"projects":[]`)
	read("get_entry", `{"project_id":"`+rw.project+`","entry":"web"}`, `"volumes":["data"]`)
	if got, _ := rw.use(t, rw.turn, "get_entry", `{"project_id":"`+rw.project+`","entry":"web"}`); strings.Contains(got, "/v") {
		t.Errorf("where a volume is mounted: %s", got)
	}
}

// Acceptance 2 and the follow-up, in whole turns.
func TestAssistantRequestInATurn(t *testing.T) {
	rw := newRequestWorld(t)
	chat := uuid.NewString()
	a := rw.cardInChat(t, chat, "request_database_restore", rw.setup(`"database":"shop"`))
	rw.chatOf(t, chat, 2)
	handle := requestHandle(a.PlanHash)
	_, _, raw := pkCall(t, rw.world, rw.tok, http.MethodGet, "/v1/assistant/chats/"+chat, "")
	if !strings.Contains(raw, `"review":"/restore/`+handle+`"`) || !strings.Contains(raw, `"state":"open"`) {
		t.Errorf("the page gets %s", raw)
	}
	if status, _ := rw.follow(t, chat, a.ID, false); status != http.StatusConflict {
		t.Errorf("before the answer: %d", status)
	}
	rw.claude.script(claudeStream(say{text: "It waits."}))
	rw.mustAsk(t, chat, "Is it done?")
	rw.chatOf(t, chat, 4)
	if err := rw.mem.ApproveRestoreRequest(t.Context(), a.PlanHash, rw.person.ID, store.DatabaseRun{ID: uuid.New(), DatabaseID: rw.shop.ID, Kind: store.RunRestore,
		Trigger: store.RunByPerson, State: store.RunQueued, SourceRunID: &rw.backup, HostID: rw.sc.host.ID, CreatedAt: rw.now}); err != nil {
		t.Fatal(err)
	}
	rw.claude.script(claudeStream(say{text: "You approved it."}))
	rw.wantFollowed(t, chat, a.ID)
	sent := rw.claude.requests()
	note := lastTurn(t, sent[len(sent)-1])
	if !strings.Contains(note, "The person approved the request to restore a backup. "+followUpResults[outcomeApproved]) || !strings.Contains(note, "database: shop") {
		t.Errorf("the note: %s", note)
	}
	for _, s := range sent {
		if strings.Contains(s, handle) || strings.Contains(s, "/restore/h-") {
			t.Error("the model got the handle")
		}
	}
	if !strings.Contains(sent[1], "It waits for the person's answer on its page. Nothing has changed.") {
		t.Errorf("while it waits the model reads %s", sent[1])
	}
	if raw, _ := json.Marshal(rw.mem.AllAudits()); strings.Contains(string(raw), handle) {
		t.Error("the trail has the handle")
	}
	if rows := auditRows(t, rw.world, rw.sc.project.ID); !slices.ContainsFunc(rows, func(r store.AuditEntry) bool {
		return r.Action == audit.ActionDatabaseRequested && r.Via == audit.ViaAssistant
	}) {
		t.Error("the trail does not say that the assistant asked")
	}
}

// A name may not hide or turn around text on the page (R6).
func TestAssistantRequestNames(t *testing.T) {
	rw := newRequestWorld(t)
	for _, name := range []string{"a\u202eb", "a\nb", "a\u200bb"} {
		raw, _ := json.Marshal(name)
		rw.refused(t, rw.turn, "request_setup", rw.inOrg(`"projects":[{"name":`+string(raw)+`}]`), errAssistantName)
		rw.refused(t, rw.turn, "request_setup", rw.inOrg(`"projects":[{"name":"x","domain":`+string(raw)+`}],"domain_id":"`+rw.domain+`"`), errAssistantName)
		rw.refused(t, rw.turn, "request_database_setup", rw.setup(`"database":`+string(raw)), errAssistantName)
	}
	// What a host allows is not in the tool (R7).
	rw.refused(t, rw.turn, "request_setup", rw.inOrg(`"projects":[{"name":"x"}],"policy":{"project":true}`), errAssistantInput)
	rw.refused(t, rw.turn, "request_setup", rw.inOrg(`"projects":[{"name":"x"}],"edge_on":true`), errAssistantInput)
	// Nothing left to ask for.
	rw.refused(t, rw.turn, "request_setup", rw.inOrg(`"projects":[{"id":"`+rw.project+`"}],"host_ids":["`+rw.host+`"],"access":"deploy"`), errAssistantAlready)
}

// A setting of a database that gets no row would be changed unseen: each field
// of databaseBody has one.
func TestDatabasePhrasesShowEverySetting(t *testing.T) {
	rows := databasePhrases(viewSettings(store.DatabaseSettings{Schedule: schedule.Rule{Every: schedule.Daily}}), "pi4")
	want := map[string][]string{"HostID": {"host"}, "URLRef": {"address_setting"}, "ReadURLRef": {"read_address_setting"}, "Network": {"network"}, "Networks": {"networks"},
		"Schemas": {"schemas"}, "Schedule": {"schedule"}, "Keep": {"keep_hourly_days", "keep_daily_days"}, "Test": {"test"}}
	n := 0
	for i := range reflect.TypeFor[databaseBody]().NumField() {
		name := reflect.TypeFor[databaseBody]().Field(i).Name
		if want[name] == nil {
			t.Errorf("%s has no row on the card", name)
		}
		for _, row := range want[name] {
			if _, ok := rows[row]; !ok {
				t.Errorf("%s: no row %s", name, row)
			}
			n++
		}
	}
	if keep := reflect.TypeFor[keepBody]().NumField(); keep != 2 || n != len(rows) {
		t.Errorf("%d rows for %d settings, %d of them how long backups stay", len(rows), n, keep)
	}
}

// What a request names can be gone when it is read back. Then there is no card,
// the new request is taken back, and the one before it stays.
func TestAssistantNoCardWithoutRows(t *testing.T) {
	rw := newRequestWorld(t)
	before := rw.card(t, "request_database_restore", rw.setup(`"database":"shop"`))
	rw.turn.prepared = false
	var made []byte
	_, err := rw.turn.ask(rw.as(t.Context(), rw.turn.p), requestedChange{
		kind: changeSetup, level: levelOrdinary, org: rw.org, pattern: "POST /v1/orgs/{id}/setup-requests", body: map[string]any{"project": map[string]string{"name": "New"}},
		stored: func(_ context.Context, hash []byte, _ *store.AssistantAction) ([]assistantField, error) {
			made = hash
			return nil, nil
		},
	})
	if !errors.Is(err, errAssistantMissing) {
		t.Fatal(err)
	}
	req, err := rw.mem.GetSetupRequest(t.Context(), made)
	if err != nil || req.State != store.RequestWithdrawn || rw.request(t, before) != store.RequestPending {
		t.Errorf("%v: the new request is %s", err, req.State)
	}
}
