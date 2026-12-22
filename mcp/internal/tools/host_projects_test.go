package tools

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
	"github.com/more-than-code/bot-control-plane/mcp/internal/auth"
)

// api-v1 v1.72: host_policy_snippet's console_url stages the project as
// well as the image, so one Apply on the Policy tab allows both.
func TestHostPolicySnippetStagesProject(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/projects/"+lnProject+"/catalog/web/host-policy-snippet" {
			t.Errorf("unexpected %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"code":"ok","msg":"ok","payload":{"image_pattern":"docker.io/library/python","project":"skill-forge","note":"The host's root applies this."}}`)
	}))
	t.Cleanup(fake.Close)
	api, err := apiclient.New(fake.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	api.SetConsoleOrigin("https://console.example")
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	Register(server, api)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			return next(auth.WithDelegatedToken(ctx, "test-delegated", nil), method, req)
		}
	})
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil).Connect(context.Background(), clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, text, out := callVR(t, cs, "host_policy_snippet", map[string]any{"project_id": lnProject, "entry": "web", "host_id": lnHost})
	if res.IsError {
		t.Fatalf("error: %s", text)
	}
	want := "https://console.example/hosts/" + lnHost + "?tab=policy&policy.add_image=docker.io%2Flibrary%2Fpython&policy.add_project=skill-forge"
	if out["console_url"] != want || !strings.Contains(text, want) || !strings.Contains(text, "allows the image and the project") {
		t.Fatalf("%v\n%s", out["console_url"], text)
	}
	if strings.Contains(text, "private_interface") {
		t.Fatalf("private_interface without the argument: %s", text)
	}

	// agent-protocol v1.34: the line that opens private ports, for a name
	// the agent would accept.
	args := map[string]any{"project_id": lnProject, "entry": "web", "host_id": lnHost, "private_interface": "tailscale0"}
	if res, text, _ = callVR(t, cs, "host_policy_snippet", args); res.IsError || !strings.Contains(text, "private_interface = \"tailscale0\"\n") {
		t.Fatalf("private interface: %s", text)
	}
	for _, bad := range []string{"lo", "docker0", "br-1", "veth1", "a b", "x\"\nedge = true"} {
		args["private_interface"] = bad
		if res, _, _ = callVR(t, cs, "host_policy_snippet", args); !res.IsError {
			t.Fatalf("accepted %q", bad)
		}
	}
}
