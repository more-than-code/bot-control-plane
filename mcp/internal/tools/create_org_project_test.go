package tools

import (
	"net/http"
	"strings"
	"testing"
)

const (
	coMe       = "GET /v1/me"
	coCreate   = "POST /v1/orgs"
	coProjects = "GET /v1/orgs/" + lnOrg + "/projects"
	coProject  = "POST /v1/orgs/" + lnOrg + "/projects"
)

func orgsBody(rows string) domainReply {
	return domainReply{http.StatusOK, okBody(`{"orgs":[` + rows + `]}`)}
}

func TestCreateOrg(t *testing.T) {
	// The caller is only a member of one with this name, which is not theirs.
	member := `{"id":"44444444-4444-4444-8444-444444444444","name":"Acme Tools","handle":"acme","role":"member"}`
	made := domainReply{http.StatusCreated, okBody(`{"id":"` + lnOrg + `","name":"Acme Tools","slug":"acme-tools","handle":"acme-tools","role":"owner"}`)}
	var calls []string
	cs := domainSession(t, map[string]domainReply{coMe: orgsBody(member), coCreate: made}, &calls)
	res, text, got := callVR(t, cs, "create_org", map[string]any{"name": " Acme Tools ", "handle": "Acme-Tools"})
	if res.IsError || got["id"] != lnOrg || got["handle"] != "acme-tools" || got["already"] != false || !strings.Contains(text, "create_project with org_id "+lnOrg) {
		t.Fatalf("%q %#v", text, got)
	}
	if _, ok := got["slug"]; ok {
		t.Fatalf("slug shown: %#v", got)
	}
	if len(calls) != 2 || calls[1] != coCreate+` {"handle":"acme-tools","name":"Acme Tools"}` {
		t.Fatalf("calls %q", calls)
	}
	res, _, _ = callVR(t, cs, "create_org", map[string]any{"name": "Acme Tools"})
	if res.IsError || calls[3] != coCreate+` {"name":"Acme Tools"}` {
		t.Fatalf("calls %q", calls)
	}
	for _, args := range []map[string]any{
		{}, {"name": "  "}, {"name": "a\nb"}, {"name": strings.Repeat("x", 81)}, {"name": "X", "handle": "a--b"}, {"name": "X", "handle": ""}, {"name": "X", "slug": "x"},
	} {
		if res, _, _ := callVR(t, cs, "create_org", args); !res.IsError {
			t.Errorf("%v accepted", args)
		}
	}
	if len(calls) != 4 {
		t.Fatalf("bad arguments reached the API: %q", calls)
	}
}

// A retry gets the person's own organization back and makes nothing.
func TestCreateOrgAlready(t *testing.T) {
	owned := `{"id":"` + lnOrg + `","name":"Acme Tools","handle":"acme-tools","role":"owner"}`
	for name, args := range map[string]map[string]any{
		"same handle": {"name": "Other name", "handle": "acme-tools"},
		"same name":   {"name": "Acme Tools"},
	} {
		var calls []string
		cs := domainSession(t, map[string]domainReply{coMe: orgsBody(owned)}, &calls)
		res, text, got := callVR(t, cs, "create_org", args)
		if res.IsError || got["already"] != true || got["id"] != lnOrg || got["name"] != "Acme Tools" || !strings.Contains(text, "nothing new was made") || len(calls) != 1 {
			t.Errorf("%s: %q %#v %q", name, text, got, calls)
		}
	}
	// The same name with another handle is another organization.
	var calls []string
	cs := domainSession(t, map[string]domainReply{coMe: orgsBody(owned), coCreate: {http.StatusConflict, `{"code":"name_unavailable","msg":"this unique name is not available"}`}}, &calls)
	res, text, _ := callVR(t, cs, "create_org", map[string]any{"name": "Acme Tools", "handle": "acme-two"})
	if !res.IsError || !strings.Contains(text, "not available") || len(calls) != 2 {
		t.Fatalf("%v %q %q", res.IsError, text, calls)
	}
}

// Over the agent limit the person gets the form filled in.
func TestCreateOrgLimitedLink(t *testing.T) {
	if got := newOrgURL(linkClient(t, "https://console.example"), "Acme & Tools", "acme-tools"); got != "https://console.example/projects?org.handle=acme-tools&org.new=QWNtZSAmIFRvb2xz" {
		t.Fatalf("link %q", got)
	}
	if got := newOrgURL(linkClient(t, ""), "Acme", ""); got != "" {
		t.Fatalf("link without a console %q", got)
	}
	cs, _ := vrSessionOrigin(t, "", "test-caller", vrConsole, nil, func(r *http.Request) (int, string) {
		if r.Method == http.MethodGet {
			return http.StatusOK, okBody(`{"orgs":[]}`)
		}
		return http.StatusTooManyRequests, `{"code":"rate_limited","msg":"rate limited"}`
	})
	// A long name in another script keeps the whole link.
	res, text, _ := callVR(t, cs, "create_org", map[string]any{"name": strings.Repeat("组", 80)})
	if !res.IsError || !strings.HasPrefix(text, "rate_limited:") || !strings.HasSuffix(text, "/projects?org.new="+strings.Repeat("57uE", 80)) {
		t.Fatalf("limit %q", text)
	}
}

func TestCreateOrgConsoleURL(t *testing.T) {
	for origin, want := range map[string]string{"https://console.example": "https://console.example/orgs/" + lnOrg, "": ""} {
		api := linkClient(t, origin)
		res := presentCreatedOrg(api, createdOrg{ID: lnOrg, Name: "Acme"}, false)
		_, text, got := callVRResult(res)
		link, _ := got["console_url"].(string)
		if link != want || strings.Contains(text, "Open: ") != (want != "") {
			t.Errorf("origin %q: %q %q", origin, link, text)
		}
	}
}

func TestCreateProject(t *testing.T) {
	row := `{"id":"` + lnProject + `","org_id":"` + lnOrg + `","name":"Demo S01","slug":"demo-s01","role":"owner"}`
	var calls []string
	cs := domainSession(t, map[string]domainReply{coProjects: {http.StatusOK, okBody(`{"items":[]}`)}, coProject: {http.StatusCreated, okBody(row)}}, &calls)
	res, text, got := callVR(t, cs, "create_project", map[string]any{"org_id": lnOrg, "name": "Demo S01"})
	if res.IsError || got["id"] != lnProject || got["slug"] != "demo-s01" || got["org_id"] != lnOrg || got["already"] != false ||
		!strings.Contains(text, "propose_setup with project_id "+lnProject) {
		t.Fatalf("%q %#v", text, got)
	}
	if len(calls) != 2 || calls[1] != coProject+` {"name":"Demo S01"}` {
		t.Fatalf("calls %q", calls)
	}
	for _, args := range []map[string]any{{"name": "X"}, {"org_id": "x", "name": "X"}, {"org_id": lnOrg, "name": " "}} {
		if res, _, _ := callVR(t, cs, "create_project", args); !res.IsError {
			t.Errorf("%v accepted", args)
		}
	}
	if len(calls) != 2 {
		t.Fatalf("bad arguments reached the API: %q", calls)
	}

	// A retry reads the list and creates nothing.
	have := domainReply{http.StatusOK, okBody(`{"items":[` + row + `]}`)}
	cs = domainSession(t, map[string]domainReply{coProjects: have}, &calls)
	res, text, got = callVR(t, cs, "create_project", map[string]any{"org_id": lnOrg, "name": "demo  s01!"})
	if res.IsError || got["already"] != true || got["id"] != lnProject || !strings.Contains(text, "nothing new was made") {
		t.Fatalf("retry %q %#v", text, got)
	}

	limited := domainReply{http.StatusTooManyRequests, `{"code":"rate_limited","msg":"rate limited"}`}
	cs = domainSession(t, map[string]domainReply{coProjects: have, coProject: limited}, &calls)
	if res, text, _ = callVR(t, cs, "create_project", map[string]any{"org_id": lnOrg, "name": "Other"}); !res.IsError || !strings.HasPrefix(text, "rate_limited:") || !strings.Contains(text, "propose_setup") {
		t.Fatalf("limit %q", text)
	}
}

// The same cases as the API's store.Slug.
func TestProjectSlug(t *testing.T) {
	for name, want := range map[string]string{
		"Demo S01": "demo-s01", "  A -- b_c! ": "a-b-c", "演示": "project", "Café 9": "caf-9",
		strings.Repeat("a", 90): strings.Repeat("a", 80), strings.Repeat("a", 79) + " b": strings.Repeat("a", 79),
	} {
		if got := projectSlug(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}
