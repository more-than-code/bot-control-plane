package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// TestHostPlaceHTTP is api-v1 v1.132: the host reads name the region's place,
// a region that is not in the table has null, and the store keeps none.
func TestHostPlaceHTTP(t *testing.T) {
	fx := newAccessFixture(t)
	host := fx.sc.host
	ctx := context.Background()
	for _, tc := range []struct{ provider, region, want string }{
		{"azure", "newzealandnorth", `["azure","newzealandnorth",{"city":"Auckland","country":"NZ"}]`},
		{"azure", "moonbase1", `["azure","moonbase1",null]`},
		{"other", "", `["other",null,null]`},
	} {
		specs := store.HostSpecs{Provider: &tc.provider}
		if tc.region != "" {
			specs.Region = &tc.region
		}
		if err := fx.w.mem.SetHostSpecs(ctx, host.ID, specs); err != nil {
			t.Fatal(err)
		}
		check := func(where string, got map[string]any) {
			t.Helper()
			s, _ := got["specs"].(map[string]any)
			if raw, _ := json.Marshal([]any{s["provider"], s["region"], s["place"]}); string(raw) != tc.want {
				t.Errorf("%s: %s, want %s", where, raw, tc.want)
			}
		}
		code, env := fx.do(actOwnerOwner, http.MethodGet, fx.hostPath(""), "")
		if code != http.StatusOK {
			t.Fatalf("read %d", code)
		}
		check("read", objectPayload(t, env))
		code, env = fx.do(actOwnerOwner, http.MethodGet, "/v1/projects/"+fx.home.ID.String()+"/hosts", "")
		if code != http.StatusOK || len(listItems(t, env)) != 1 {
			t.Fatalf("list %d %v", code, env)
		}
		check("list", listItems(t, env)[0])
		stored, err := fx.w.mem.GetHost(ctx, host.ID)
		if err != nil || stored.Specs == nil || stored.Specs.Place != nil {
			t.Fatalf("stored %#v %v", stored.Specs, err)
		}
	}
}
