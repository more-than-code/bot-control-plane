package store

import "testing"

func TestDifferentWorkload(t *testing.T) {
	s := func(v string) *string { return &v }
	ctr := func(name string) Discovered { return Discovered{Kind: "container", ContainerName: s(name)} }
	unit := func(scope, name string) Discovered {
		return Discovered{Kind: "systemd", SystemdUnit: s(name), SystemdScope: s(scope)}
	}
	cases := []struct {
		name string
		row  Discovered
		item Discovered
		want bool
	}{
		{"other container", ctr("adminer"), ctr("p-adminer"), true},
		{"same container", ctr("p-adminer"), ctr("p-adminer"), false},
		{"container vs unit", ctr("web"), unit("system", "web.service"), true},
		{"other unit", unit("system", "a.service"), unit("system", "b.service"), true},
		{"same unit", unit("system", "a.service"), unit("system", "a.service"), false},
		{"same unit other scope", unit("user", "a.service"), unit("system", "a.service"), true},
		{"process row", Discovered{Kind: "process"}, ctr("p-web"), false},
		{"container row without name", Discovered{Kind: "container"}, ctr("p-web"), false},
		{"process report", ctr("web"), Discovered{Kind: "process"}, false},
	}
	for _, c := range cases {
		if got := DifferentWorkload(c.row.Kind, c.row.ContainerName, c.row.SystemdUnit, c.row.SystemdScope, c.item); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestReportedNames(t *testing.T) {
	unit := "u.service"
	got := ReportedNames([]Discovered{
		{Name: "a"},
		{Name: "b", Owner: &DiscoveredOwner{Kind: "image", Project: "p", Entry: "e"}},
		{Name: "c", SystemdUnit: &unit},
	})
	for _, n := range []string{"a", "b", "e", "c", "u.service"} {
		if !got[n] {
			t.Errorf("missing %s", n)
		}
	}
}
