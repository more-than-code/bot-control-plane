package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The tools that prepare a change of the setup (docs/spec-deploy-agent.md, step
// 3). The model names only what is to change; the server puts it into what is
// stored, and reads the card's rows from the plan, so a card shows also what the
// model did not know or did not say.

const (
	changeCreate = "create"
	changeEntry  = "change"
	changeCopy   = "copy"
	changeDelete = "delete"
	changeEnv    = "env"
	changeRoutes = "routes"
	changeChecks = "health_checks"
	changeRemove = "remove"

	levelHighest = "highest" // something is deleted

	// The most a row of a card may hold, in the browser's characters. Past it the
	// console would have to cut the row, so there is no card.
	cardFieldChars = 400
	cardValueChars = 1000

	hiddenValue = "••••"
)

var (
	errAssistantAction   = errors.New("action must be create, change, copy or delete")
	errAssistantSetting  = errors.New("secrets and files cannot be set here: show the button to the project's page. The other settings are those in this tool's description")
	errAssistantSecret   = errors.New("this holds a secret or something that looks like one, so there is no card: the person enters it on the project's page. Do not repeat it")
	errAssistantNothing  = errors.New("this would change nothing: it is set like that already")
	errAssistantLong     = errors.New("one of the values is too long for a card: the person does it on the project's page")
	errAssistantPath     = errors.New("this hostname has web addresses with a path: give path_prefix too, / for the whole hostname")
	errAssistantCheck    = errors.New("several health checks look at this port: give the path too")
	errAssistantHostOnly = errors.New("this service belongs to no project, so its checks are changed on the host's page")
)

const (
	propSettings = `"settings":{"type":"object","description":"For create and change: only the settings to set. A setting left out keeps its value; null takes it away. create needs image.","additionalProperties":false,"properties":{
"image":{"type":["string","null"],"description":"Name and version, such as ghcr.io/owner/app:1.2."},
"kind":{"type":["string","null"],"enum":["service","job",null]},
"ports":{"type":["array","null"],"description":"All ports, as this list replaces the one before (get_entry has it).","items":{"type":"object","properties":{"host":{"type":"integer"},"container":{"type":"integer"},"public":{"type":"boolean"},"private":{"type":"boolean"}},"required":["host","container"],"additionalProperties":false}},
"env":{"type":["object","null"],"description":"Plain settings by name. null as a value removes that one. Never a secret.","additionalProperties":{"type":["string","null"]}},
"env_sets":{"type":["array","null"],"description":"All env sets, by name, as this list replaces the one before.","items":{"type":"string"}},
"volumes":{"type":["object","null"],"description":"Volumes by name. null as a value removes that one from the settings.","additionalProperties":{"type":["object","null"],"properties":{"target":{"type":"string"},"read_only":{"type":"boolean"}},"required":["target"],"additionalProperties":false}},
"command":{"type":["array","null"],"items":{"type":"string"}},
"entrypoint":{"type":["array","null"],"items":{"type":"string"}},
"healthcheck":{"type":["object","null"],"description":"A command run inside the container.","properties":{"test":{"type":"array","items":{"type":"string"}},"interval_sec":{"type":"integer"},"timeout_sec":{"type":"integer"},"retries":{"type":"integer"},"start_period_sec":{"type":"integer"}},"required":["test"],"additionalProperties":false},
"logging":{"type":["object","null"],"properties":{"max_size_mb":{"type":"integer"},"max_files":{"type":"integer"}},"required":["max_size_mb","max_files"],"additionalProperties":false},
"health_policy":{"type":["object","null"],"properties":{"on_deploy_failure":{"type":"string","enum":["rollback","stop","keep"]},"on_unhealthy":{"type":"string","enum":["none","restart","rollback"]},"unhealthy_after_sec":{"type":"integer"},"max_actions_per_hour":{"type":"integer"}},"additionalProperties":false},
"restart":{"type":["string","null"],"enum":["no","on-failure","unless-stopped",null]},
"user":{"type":["string","null"]},
"healthy_after_sec":{"type":["integer","null"]},
"timeout_sec":{"type":["integer","null"]},
"memory_mb":{"type":["integer","null"]},
"networks":{"type":["array","null"],"description":"All shared networks, as this list replaces the one before.","items":{"type":"string"}},
"network":{"type":["string","null"],"description":"host, or null for a network of its own."}}}`
	propAction   = `"action":{"type":"string","enum":["create","change","copy","delete"]}`
	propNewEntry = `"entry":{"type":"string","description":"The name of the catalog entry, from list_services, or for create the name it gets."}`
	propNewName  = `"new_name":{"type":"string","description":"For copy: the name of the copy."}`
	propEnvSet   = `"env_set":{"type":"string","description":"The name of an env set, from get_entry or the person."}`
	propValues   = `"values":{"type":"object","description":"Plain settings by name, only those to add or change. null removes one. Never a secret.","additionalProperties":{"type":["string","null"]}}`
	propRoutes   = `"routes":{"type":"array","description":"Only the web addresses to add, change or remove. The others stay.","items":{"type":"object","properties":{"hostname":{"type":"string"},"path_prefix":{"type":"string","description":"Such as /api. Leave it out for the whole hostname."},"port":{"type":"integer","description":"The port in the container it leads to: container in get_entry's ports."},"remove":{"type":"boolean"}},"required":["hostname"],"additionalProperties":false}}`
	propChecks   = `"checks":{"type":"array","description":"Only the checks to add, change or remove, by protocol and port. The others stay.","items":{"type":"object","properties":{"protocol":{"type":"string","enum":["http","tcp"]},"port":{"type":"integer"},"path":{"type":"string","description":"For http, such as /healthz."},"interval_sec":{"type":"integer"},"expect_status_min":{"type":"integer"},"expect_status_max":{"type":"integer"},"enabled":{"type":"boolean"},"remove":{"type":"boolean"}},"required":["protocol","port"],"additionalProperties":false}}`
)

func assistantSetups(card string) []assistantToolSpec {
	return []assistantToolSpec{
		{"prepare_entry", "Prepares creating, changing, copying or deleting one catalog entry (a service or job of an image). Nothing is deployed or stopped by it: after a create or a change, prepare a deploy. A deleted entry's container keeps running, so prepare_remove comes first." + card,
			objectSchema(`"project_id","action","entry"`, propProject, propAction, propNewEntry, propNewName, propSettings), (*assistantTurn).prepareEntry},
		{"prepare_env_settings", "Prepares changing the plain settings of an env set that exists. A service gets them at its next deploy." + card,
			objectSchema(`"project_id","env_set","values"`, propProject, propEnvSet, propValues), (*assistantTurn).prepareEnv},
		{"prepare_routes", "Prepares changing the web addresses that lead to one catalog entry. The hostname must be of a domain that is assigned to the project." + card,
			objectSchema(`"project_id","entry","routes"`, propProject, propEntry, propRoutes), (*assistantTurn).prepareRoutes},
		{"prepare_health_checks", "Prepares changing the health checks Deploybot makes of one service." + card,
			objectSchema(`"project_id","service_id","checks"`, propProject, propService, propChecks), (*assistantTurn).prepareChecks},
		{"prepare_remove", "Prepares removing the container of one catalog entry, also of a deleted one, from one host. The service stops there; its volumes and its entry stay." + card,
			objectSchema(`"project_id","entry","host_id"`, propProject, propEntry, propHost), (*assistantTurn).prepareRemove},
	}
}

// planRows reads a card's rows from the plan, and the level they ask for.
type planRows func(context.Context, *planSink) (rows []assistantField, level string, err error)

// cardRows are rows as a card may hold them: whole, and without a secret.
func cardRows(rows []assistantField) ([]assistantField, error) {
	chars := func(s string) int { return len(utf16.Encode([]rune(s))) }
	for i, row := range rows {
		if cleanText(row.To) != row.To {
			return nil, errAssistantSecret
		}
		row.From = cleanText(row.From)
		if chars(row.Field) > cardFieldChars || chars(row.From) > cardValueChars || chars(row.To) > cardValueChars {
			return nil, errAssistantLong
		}
		rows[i] = row
	}
	return rows, nil
}

func (t *assistantTurn) prepareEntry(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Entry == "" {
		return nil, errAssistantInput
	}
	if in.Action == changeCreate {
		spec, err := mergeSettings(map[string]json.RawMessage{}, in.Settings)
		if err != nil {
			return nil, err
		}
		return t.prepare(ctx, in, preparedChange{
			kind: changeCreate, level: levelOrdinary, pattern: "POST /v1/projects/{id}/catalog",
			body: map[string]any{"name": in.Entry, "kind": "image", "spec": spec}, rows: t.entryRows,
		})
	}
	entry, err := t.imageEntry(ctx, in)
	if err != nil {
		return nil, err
	}
	switch in.Action {
	case changeEntry:
		spec, err := mergeSettings(entry.spec, in.Settings)
		if err != nil {
			return nil, err
		}
		return t.prepare(ctx, in, preparedChange{
			kind: changeEntry, level: levelOrdinary, pattern: "PUT /v1/projects/{id}/catalog/{name}",
			body: map[string]any{"kind": "image", "spec": spec}, rows: t.entryRows,
		})
	case changeCopy:
		return t.prepare(ctx, in, preparedChange{
			kind: changeCopy, level: levelOrdinary, pattern: "POST /v1/projects/{id}/catalog/{name}/clone",
			entry: in.NewName, body: map[string]any{"name": in.NewName}, rows: t.copyRows,
		})
	case changeDelete:
		return t.prepare(ctx, in, preparedChange{kind: changeDelete, level: levelHighest, pattern: "DELETE /v1/projects/{id}/catalog/{name}", rows: t.deleteRows})
	}
	return nil, errAssistantAction
}

// mergeSettings puts the given settings into an entry's stored ones. env and
// volumes are merged by name: the model does not see what is there.
func mergeSettings(stored, given map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	if len(given) == 0 {
		return nil, errAssistantInput
	}
	for name, value := range given {
		none := string(value) == "null"
		switch name {
		case "image", "kind", "ports", "env_sets", "command", "entrypoint", "healthcheck", "logging", "health_policy", "restart", "user",
			"healthy_after_sec", "timeout_sec", "memory_mb", "networks", "network":
		case "env":
			if none {
				break
			}
			env, change := map[string]string{}, map[string]*string{}
			if raw, ok := stored[name]; ok && json.Unmarshal(raw, &env) != nil {
				return nil, errAssistantRead
			}
			if json.Unmarshal(value, &change) != nil {
				return nil, errAssistantInput
			}
			for key, v := range change {
				switch {
				case v == nil:
					delete(env, key)
				case catalog.LooksSecretNotPath(key):
					return nil, errAssistantSecret
				default:
					if env == nil {
						env = map[string]string{}
					}
					env[key] = *v
				}
			}
			value, _ = json.Marshal(env)
		case "volumes":
			if none {
				break
			}
			var volumes []catalog.Volume
			change := map[string]*catalog.Volume{}
			if raw, ok := stored[name]; ok && json.Unmarshal(raw, &volumes) != nil {
				return nil, errAssistantRead
			}
			if json.Unmarshal(value, &change) != nil {
				return nil, errAssistantInput
			}
			for _, key := range slices.Sorted(maps.Keys(change)) {
				v := change[key]
				i := slices.IndexFunc(volumes, func(old catalog.Volume) bool { return old.Name == key })
				switch {
				case v == nil && i >= 0:
					volumes = slices.Delete(volumes, i, i+1)
				case v == nil:
				case i >= 0:
					volumes[i] = catalog.Volume{Name: key, Target: v.Target, ReadOnly: v.ReadOnly}
				default:
					volumes = append(volumes, catalog.Volume{Name: key, Target: v.Target, ReadOnly: v.ReadOnly})
				}
			}
			value, _ = json.Marshal(nonNilSlice(volumes))
		default:
			return nil, errAssistantSetting
		}
		if none {
			delete(stored, name)
			continue
		}
		stored[name] = value
	}
	return stored, nil
}

// entryRows are the fields the plan of a new or changed entry sets.
func (t *assistantTurn) entryRows(ctx context.Context, plan *planSink) ([]assistantField, string, error) {
	c, err := t.s.Store.GetCatalogWriteConfirmation(ctx, plan.hash)
	if err != nil {
		return nil, "", errAssistantRead
	}
	next, err := catalog.ParseStored(c.Body)
	if err != nil {
		return nil, "", errAssistantRead
	}
	var old catalog.Image
	if c.BaseSpecHash != "" {
		now, err := t.s.Store.GetCatalogEntry(ctx, c.ProjectID, c.EntryName)
		if err != nil || now.SpecHash != c.BaseSpecHash {
			return nil, "", errAssistantRead
		}
		if old, err = catalog.ParseStored(now.ImageRaw); err != nil {
			return nil, "", errAssistantRead
		}
	}
	if secretOrNone(old.SecretEnv) != secretOrNone(next.SecretEnv) || fileOrNone(old.Files) != fileOrNone(next.Files) {
		t.s.logger().Error("an assistant's change of an entry would change its files or saved values")
		return nil, "", errAssistantRead
	}
	rows, level := imageRows(old, next)
	if c.BaseSpecHash == "" { // a new entry: nothing was there, and nothing runs
		for i := range rows {
			rows[i].From = ""
		}
		level = levelOrdinary
	}
	return rows, level, nil
}

// copyRows are where the new entry comes from, and what it does not share with it.
func (t *assistantTurn) copyRows(ctx context.Context, plan *planSink) ([]assistantField, string, error) {
	c, err := t.s.Store.GetCatalogWriteConfirmation(ctx, plan.hash)
	if err != nil {
		return nil, "", errAssistantRead
	}
	source, err := t.s.Store.GetCatalogEntry(ctx, c.ProjectID, store.CloneSource(c.Body))
	if err != nil || source.SpecHash != c.BaseSpecHash {
		return nil, "", errAssistantRead
	}
	image, err := catalog.ParseStored(source.ImageRaw)
	if err != nil {
		return nil, "", errAssistantRead
	}
	rows := []assistantField{{Field: "copied_from", To: source.Name}}
	if _, keys := rewritePrivateRefs(image.SecretEnv, source.Name, c.EntryName); len(keys) > 0 {
		rows = append(rows, assistantField{Field: "private_keys", To: keyCount(len(keys)) + ", with the same values"})
	}
	if len(image.Volumes) > 0 {
		names := make([]string, len(image.Volumes))
		for i, v := range image.Volumes {
			names[i] = v.Name
		}
		rows = append(rows, assistantField{Field: "volumes", To: "new and empty: " + strings.Join(names, ", ")})
	}
	return rows, levelOrdinary, nil
}

// deleteRows are what goes with a deleted entry: its web addresses and the
// secrets kept for it alone. The confirm refuses when it got others since.
func (t *assistantTurn) deleteRows(ctx context.Context, plan *planSink) ([]assistantField, string, error) {
	c, err := t.s.Store.GetCatalogWriteConfirmation(ctx, plan.hash)
	if err != nil {
		return nil, "", errAssistantRead
	}
	entry, err := t.s.Store.GetCatalogEntry(ctx, c.ProjectID, c.EntryName)
	if err != nil || entry.SpecHash != c.BaseSpecHash {
		return nil, "", errAssistantRead
	}
	routes, err := t.s.entryRoutes(ctx, c.ProjectID, entry.ID)
	if err != nil {
		return nil, "", errAssistantRead
	}
	keys, err := t.s.privateKeys(ctx, c.ProjectID, entry.Name)
	if err != nil {
		return nil, "", errAssistantRead
	}
	bodies := make([]routeBody, len(routes))
	for i, r := range routes {
		bodies[i] = bodyOf(r)
	}
	rows := mapRows(routePhrases(bodies), nil)
	if len(keys) > 0 {
		rows = append(rows, assistantField{Field: "private_keys", From: keyCount(len(keys))})
	}
	return rows, levelHighest, nil
}

// imageRows is one row for each setting that differs, but secret_env and files,
// which the assistant never changes. A test holds it against catalog.Image.
func imageRows(old, next catalog.Image) ([]assistantField, string) {
	var rows []assistantField
	level := levelOrdinary
	add := func(field, from, to string, interrupts bool) {
		if from == to {
			return
		}
		rows = append(rows, assistantField{Field: field, From: from, To: to})
		if interrupts {
			level = levelInterrupts
		}
	}
	text := func(s string) string {
		if s == "" {
			return ""
		}
		return planText(s)
	}
	health := func(h *catalog.Healthcheck) string {
		if h == nil {
			return ""
		}
		return healthcheckPhrase(*h)
	}
	logging := func(l *catalog.LogLimit) string {
		if l == nil {
			return ""
		}
		return loggingPhrase(*l)
	}
	memory := func(mb *int) string {
		if mb == nil {
			return ""
		}
		return memoryPhrase(mb)
	}
	number := func(n int) string { // 0 is Deploybot's default
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	repository := func(image string) string {
		ref, err := catalog.ParseImageRef(image)
		if err != nil {
			return image
		}
		return ref.Host + "/" + ref.Path
	}
	add("image", text(old.Image), text(next.Image), repository(old.Image) != repository(next.Image))
	add("kind", old.Kind, next.Kind, false)
	add("ports", portsPhrase(old.Ports), portsPhrase(next.Ports), true)
	add("env_sets", listPhrase(old.EnvSets), listPhrase(next.EnvSets), false)
	rows = append(rows, envRows(old.Env, next.Env)...)
	add("volumes", volumePhrase(old.Volumes), volumePhrase(next.Volumes), true)
	add("command", argvPhrase(old.Command), argvPhrase(next.Command), true)
	add("entrypoint", argvPhrase(old.Entrypoint), argvPhrase(next.Entrypoint), true)
	add("healthcheck", health(old.Healthcheck), health(next.Healthcheck), false)
	add("logging", logging(old.Logging), logging(next.Logging), false)
	add("health_policy", policyPhrase(old.HealthPolicy.Effective()), policyPhrase(next.HealthPolicy.Effective()), false)
	add("restart", text(old.Restart), text(next.Restart), false)
	add("user", text(old.User), text(next.User), true)
	add("healthy_after_sec", number(old.HealthyAfterSec), number(next.HealthyAfterSec), false)
	add("timeout_sec", number(old.TimeoutSec), number(next.TimeoutSec), false)
	add("memory", memory(old.MemoryMB), memory(next.MemoryMB), false)
	add("networks", listPhrase(old.Networks), listPhrase(next.Networks), true)
	add("network", text(old.Network), text(next.Network), true)
	return rows, level
}

// envRows is one row for each plain setting that differs. A value kept under a
// name like a secret's is not shown.
func envRows(old, next map[string]string) []assistantField {
	value := func(env map[string]string, key string) string {
		v, ok := env[key]
		switch {
		case !ok:
			return ""
		case catalog.LooksSecretNotPath(key):
			return hiddenValue
		}
		return planText(v)
	}
	all := map[string]bool{}
	for key := range old {
		all[key] = true
	}
	for key := range next {
		all[key] = true
	}
	var rows []assistantField
	for _, key := range slices.Sorted(maps.Keys(all)) {
		before, was := old[key]
		after, is := next[key]
		if was != is || before != after {
			rows = append(rows, assistantField{Field: "env:" + key, From: value(old, key), To: value(next, key)})
		}
	}
	return rows
}

func (t *assistantTurn) prepareEnv(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.EnvSet == "" || len(in.Values) == 0 {
		return nil, errAssistantInput
	}
	path := map[string]string{"id": in.ProjectID, "set": in.EnvSet}
	var got struct {
		Keys []envKeyNamesOnly `json:"keys"`
	}
	if err := t.read(ctx, "GET /v1/projects/{id}/env-sets/{set}", path, nil, nil, &got); err != nil {
		return nil, err
	}
	set, add, remove := map[string]string{}, []envCreateKey{}, []string{}
	for _, key := range slices.Sorted(maps.Keys(in.Values)) {
		value := in.Values[key]
		i := slices.IndexFunc(got.Keys, func(k envKeyNamesOnly) bool { return k.Key == key })
		switch {
		case i >= 0 && got.Keys[i].IsSecret, value != nil && catalog.LooksSecretNotPath(key):
			return nil, errAssistantSecret
		case value == nil:
			remove = append(remove, key)
		case i >= 0:
			set[key] = *value
		default:
			add = append(add, envCreateKey{Key: key, Value: value})
		}
	}
	return t.prepare(ctx, in, preparedChange{
		kind: changeEnv, level: levelOrdinary, pattern: "PATCH /v1/projects/{id}/env-sets/{set}", path: path, entry: in.EnvSet,
		body: map[string]any{"set": set, "add": add, "remove": remove}, rows: t.envSetRows,
	})
}

func (t *assistantTurn) envSetRows(ctx context.Context, plan *planSink) ([]assistantField, string, error) {
	c, err := t.s.Store.GetEnvSetConfirmation(ctx, plan.hash)
	if err != nil {
		return nil, "", errAssistantRead
	}
	var body envChangePlanBody
	if json.Unmarshal(c.Body, &body) != nil || body.Action != envChangeUpdate || len(body.MakeSecret) > 0 {
		return nil, "", errAssistantRead
	}
	stored, err := t.s.Store.ListEnvMaterial(ctx, c.ProjectID, c.SetName)
	if err != nil || store.EnvStateHash(stored) != body.State {
		return nil, "", errAssistantRead
	}
	old, next := map[string]string{}, map[string]string{}
	secrets := map[string]bool{}
	for _, m := range stored {
		if secrets[m.Key] = m.IsSecret; !m.IsSecret {
			old[m.Key], next[m.Key] = m.Plain, m.Plain
		}
	}
	for key, value := range body.Set {
		next[key] = value
	}
	for _, k := range body.Add {
		if k.IsSecret || k.Value == nil {
			return nil, "", errAssistantRead
		}
		next[k.Key] = *k.Value
	}
	for _, key := range body.Remove {
		delete(next, key)
	}
	for _, key := range slices.Concat(slices.Sorted(maps.Keys(body.Set)), body.Remove) {
		if secrets[key] {
			return nil, "", errAssistantRead
		}
	}
	return envRows(old, next), levelOrdinary, nil
}

// assistantRouteIn is one web address to add, change or remove.
type assistantRouteIn struct {
	Hostname   string  `json:"hostname"`
	PathPrefix *string `json:"path_prefix"`
	Port       int     `json:"port"`
	Remove     bool    `json:"remove"`
}

func (t *assistantTurn) prepareRoutes(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Entry == "" || len(in.Routes) == 0 {
		return nil, errAssistantInput
	}
	var got struct {
		Routes []routeBody `json:"items"`
	}
	if err := t.read(ctx, routeEntry+"/routes", map[string]string{"id": in.ProjectID, "name": in.Entry}, nil, nil, &got); err != nil {
		return nil, err
	}
	routes := got.Routes
	for _, r := range in.Routes {
		host := func(old routeBody) bool { return strings.EqualFold(old.Hostname, r.Hostname) }
		i := slices.IndexFunc(routes, func(old routeBody) bool {
			return host(old) && strings.EqualFold(old.PathPrefix, valueOr(r.PathPrefix, "/"))
		})
		switch {
		case i < 0 && r.PathPrefix == nil && slices.ContainsFunc(routes, host):
			return nil, errAssistantPath
		case i < 0 && r.Remove:
			return nil, errAssistantMissing
		case i < 0:
			routes = append(routes, routeBody{Hostname: r.Hostname, PathPrefix: valueOr(r.PathPrefix, "/"), Port: r.Port, NoStorePaths: []string{}})
		case r.Remove:
			routes = slices.Delete(routes, i, i+1)
		default:
			routes[i].Port = r.Port
		}
	}
	return t.prepare(ctx, in, preparedChange{
		kind: changeRoutes, level: levelInterrupts, pattern: "PUT /v1/projects/{id}/catalog/{name}/routes",
		body: map[string]any{"routes": nonNilSlice(routes)}, rows: t.routeRows,
	})
}

func valueOr[T any](v *T, or T) T {
	if v == nil {
		return or
	}
	return *v
}

func (t *assistantTurn) routeRows(ctx context.Context, plan *planSink) ([]assistantField, string, error) {
	c, err := t.s.Store.GetEdgeConfirmation(ctx, plan.hash)
	if err != nil || c.Kind != store.EdgePlanRoutes {
		return nil, "", errAssistantRead
	}
	var body routesPlanBody
	stored, err := t.s.entryRoutes(ctx, *c.ProjectID, *c.EntryID)
	if err != nil || json.Unmarshal(c.Body, &body) != nil || body.State != routesState(stored) {
		return nil, "", errAssistantRead
	}
	now := make([]routeBody, len(stored))
	for i, r := range stored {
		now[i] = bodyOf(r)
	}
	return mapRows(routePhrases(now), routePhrases(body.Routes)), levelInterrupts, nil
}

// routePhrases is each web address and where it leads.
func routePhrases(routes []routeBody) map[string]string {
	out := make(map[string]string, len(routes))
	for _, r := range routes {
		out["route:"+r.Hostname+strings.TrimSuffix(r.PathPrefix, "/")] = "port " + strconv.Itoa(r.Port) + routeOptions(r)
	}
	return out
}

// mapRows is one row for each field whose phrase differs.
func mapRows(old, next map[string]string) []assistantField {
	all := map[string]bool{}
	for field := range old {
		all[field] = true
	}
	for field := range next {
		all[field] = true
	}
	var rows []assistantField
	for _, field := range slices.Sorted(maps.Keys(all)) {
		if old[field] != next[field] {
			rows = append(rows, assistantField{Field: field, From: old[field], To: next[field]})
		}
	}
	return rows
}

// assistantCheckIn is one health check to add, change or remove.
type assistantCheckIn struct {
	checkIn
	Remove bool `json:"remove"`
}

func (t *assistantTurn) prepareChecks(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || !uuidIn(in.ServiceID) || len(in.Checks) == 0 {
		return nil, errAssistantInput
	}
	path := map[string]string{"id": in.ServiceID}
	var svc struct {
		store.Service
		Checks []checkIn `json:"health_checks"`
	}
	if err := t.read(ctx, "GET /v1/services/{id}", path, nil, nil, &svc); err != nil {
		return nil, err
	}
	if svc.ProjectID == nil {
		return nil, errAssistantHostOnly
	}
	if project, _ := uuid.Parse(in.ProjectID); project != *svc.ProjectID {
		return nil, errAssistantMissing
	}
	checks := svc.Checks
	for _, c := range in.Checks {
		if c.Protocol == nil || c.Port == nil {
			return nil, errAssistantInput
		}
		on := func(old checkIn) bool { return *old.Protocol == *c.Protocol && *old.Port == *c.Port }
		i := slices.IndexFunc(checks, on)
		if i >= 0 && slices.ContainsFunc(checks[i+1:], on) {
			if i = slices.IndexFunc(checks, func(old checkIn) bool { return on(old) && valueOr(old.Path, "") == valueOr(c.Path, "") }); i < 0 {
				return nil, errAssistantCheck
			}
		}
		switch {
		case c.Remove && (i < 0 || c.Path != nil && *c.Path != valueOr(checks[i].Path, "")):
			return nil, errAssistantMissing
		case i < 0:
			checks = append(checks, c.checkIn)
		case c.Remove:
			checks = slices.Delete(checks, i, i+1)
		default:
			old := &checks[i]
			old.Path, old.Interval, old.Enabled = cmp.Or(c.Path, old.Path), cmp.Or(c.Interval, old.Interval), cmp.Or(c.Enabled, old.Enabled)
			old.ExpectMin, old.ExpectMax = cmp.Or(c.ExpectMin, old.ExpectMin), cmp.Or(c.ExpectMax, old.ExpectMax)
		}
	}
	in.HostID = svc.HostID.String()
	return t.prepare(ctx, in, preparedChange{
		kind: changeChecks, level: levelOrdinary, pattern: "PUT /v1/services/{id}/health-checks", path: path,
		entry: valueOr(svc.CatalogEntry, svc.Name), onHost: true,
		body: map[string]any{"checks": nonNilSlice(checks)}, rows: t.checkRows,
	})
}

func (t *assistantTurn) checkRows(ctx context.Context, plan *planSink) ([]assistantField, string, error) {
	c, err := t.s.Store.GetServiceConfirmation(ctx, plan.hash)
	if err != nil {
		return nil, "", errAssistantRead
	}
	list, err := t.s.Store.ListHealthChecks(ctx, c.ServiceID)
	stored := store.HealthCheckInputs(list)
	if err != nil || string(store.HealthSetHash(stored)) != string(c.CurrentHash) {
		return nil, "", errAssistantRead
	}
	// Checks of one port share a row, so none can hide another.
	phrases := func(checks []store.HealthCheckInput) map[string]string {
		out := map[string][]string{}
		for _, c := range checks {
			var parts []string
			if c.Protocol == "http" {
				parts = append(parts, planText(valueOr(c.Path, "")), fmt.Sprintf("status %d-%d", c.ExpectStatusMin, c.ExpectStatusMax))
			}
			parts = append(parts, fmt.Sprintf("every %d s", c.IntervalSec))
			if !c.Enabled {
				parts = append(parts, "off")
			}
			field := "check:" + c.Protocol + " " + strconv.Itoa(c.Port)
			out[field] = append(out[field], strings.Join(parts, ", "))
		}
		rows := map[string]string{}
		for field, parts := range out {
			slices.Sort(parts)
			rows[field] = strings.Join(parts, "; ")
		}
		return rows
	}
	return mapRows(phrases(stored), phrases(c.Checks)), levelOrdinary, nil
}

// prepareRemove takes an entry's container off a host. For an entry that is
// deleted the API has a route of its own.
func (t *assistantTurn) prepareRemove(ctx context.Context, in assistantInput) (any, error) {
	path, err := in.entryOnHost()
	if err != nil {
		return nil, err
	}
	change := preparedChange{kind: changeRemove, level: levelHighest, pattern: "POST /v1/projects/{id}/catalog/{name}/remove",
		onHost: true, body: map[string]any{"host_id": in.HostID}}
	switch _, err := t.imageEntry(ctx, in); {
	case errors.Is(err, errAssistantMissing):
		change.pattern, change.body = "POST /v1/projects/{id}/hosts/{host_id}/services/{entry}/remove", nil
		change.path = map[string]string{"id": path["id"], "host_id": in.HostID, "entry": in.Entry}
	case err != nil:
		return nil, err
	}
	return t.prepare(ctx, in, change)
}
