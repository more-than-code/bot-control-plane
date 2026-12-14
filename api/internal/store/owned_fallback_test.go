package store

import (
	"errors"
	"testing"
)

func TestOwnedFallbackName(t *testing.T) {
	str := func(s string) *string { return &s }
	items := []Discovered{
		{Name: "serve", Owner: &DiscoveredOwner{Kind: "image", Project: "a", Entry: "serve"}},
		{Name: "serve-2", Kind: "container", ContainerName: str("b-serve"), Owner: &DiscoveredOwner{Kind: "image", Project: "b", Entry: "serve"}},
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
		{"own row, ownership ended, same container", map[string]*FallbackRow{"b-serve": {Source: "discovered", Same: true, Kind: "container", Container: str("b-serve")}}, "b-serve"},
		{"own row, ownership ended, another container", map[string]*FallbackRow{"b-serve": {Source: "discovered", Same: true, Kind: "container", Container: str("other")}}, "b-serve-2"},
		{"org-level row: v1.69 decides", map[string]*FallbackRow{"b-serve": {Source: "discovered", OrgLevel: true}}, "b-serve"},
		{"own row of another entry", map[string]*FallbackRow{"b-serve": {Source: "owned", Same: true, CatalogEntry: str("b-serve")}}, "b-serve-2"},
		{"another project's row, then reported name", map[string]*FallbackRow{"b-serve": {Source: "owned"}, "b-serve-2": {Source: "declared", Same: true}}, "b-serve-4"},
	}
	for _, c := range cases {
		rows = c.rows
		got, err := OwnedFallbackName("b", "serve", "", items, 1, row)
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	// The project's live row for the entry keeps its name even when a lower
	// candidate is free (DD re3c), unless another item of the report names it.
	rows = nil
	if got, err := OwnedFallbackName("b", "serve", "b-serve-2", items, 1, row); err != nil || got != "b-serve-2" {
		t.Errorf("keep: %q %v", got, err)
	}
	if got, err := OwnedFallbackName("b", "serve", "b-serve-3", items, 1, row); err != nil || got != "b-serve" {
		t.Errorf("keep reported by another item: %q %v", got, err)
	}
	if _, err := OwnedFallbackName("b", "serve", "", items, 1, func(string) (*FallbackRow, error) { return &FallbackRow{Source: "declared"}, nil }); !errors.Is(err, ErrConflict) {
		t.Errorf("no free name: %v", err)
	}
	// Its own reported name is not another item's.
	if ReportedByOther(items, 1, "serve-2") || !ReportedByOther(items, 1, "serve") {
		t.Error("ReportedByOther")
	}
}
