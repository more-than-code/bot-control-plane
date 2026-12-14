package store

import (
	"errors"
	"testing"
)

func TestOwnedFallbackName(t *testing.T) {
	str := func(s string) *string { return &s }
	items := []Discovered{
		{Name: "serve", Owner: &DiscoveredOwner{Kind: "image", Project: "a", Entry: "serve"}},
		{Name: "serve-2", Owner: &DiscoveredOwner{Kind: "image", Project: "b", Entry: "serve"}},
		{Name: "b-serve-3", Kind: "container"},
	}
	rows := map[string]*FallbackRow{}
	row := func(n string) (*FallbackRow, error) { return rows[n], nil }
	cases := []struct {
		name string
		rows map[string]*FallbackRow
		want string
	}{
		{"free", nil, "b-serve"},
		{"own row for the entry", map[string]*FallbackRow{"b-serve": {Source: "owned", Same: true, CatalogEntry: str("serve")}}, "b-serve"},
		{"own row whose ownership ended", map[string]*FallbackRow{"b-serve": {Source: "discovered", Same: true}}, "b-serve"},
		{"org-level row: v1.69 decides", map[string]*FallbackRow{"b-serve": {Source: "discovered", OrgLevel: true}}, "b-serve"},
		{"own row of another entry", map[string]*FallbackRow{"b-serve": {Source: "owned", Same: true, CatalogEntry: str("b-serve")}}, "b-serve-2"},
		{"another project's row, then reported name", map[string]*FallbackRow{"b-serve": {Source: "owned"}, "b-serve-2": {Source: "declared", Same: true}}, "b-serve-4"},
	}
	for _, c := range cases {
		rows = c.rows
		got, err := OwnedFallbackName("b", "serve", items, 1, row)
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	rows = nil
	if _, err := OwnedFallbackName("b", "serve", items, 1, func(string) (*FallbackRow, error) { return &FallbackRow{Source: "declared"}, nil }); !errors.Is(err, ErrConflict) {
		t.Errorf("no free name: %v", err)
	}
	// Its own reported name is not another item's.
	if ReportedByOther(items, 1, "serve-2") || !ReportedByOther(items, 1, "serve") {
		t.Error("ReportedByOther")
	}
}
