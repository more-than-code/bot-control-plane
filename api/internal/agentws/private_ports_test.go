package agentws

import "testing"

// api-v1 v1.83: hello programs.private_ports is kept when it is well formed,
// and a bad value drops only that key, never the host's programs.
func TestParseProgramsPrivatePorts(t *testing.T) {
	for _, good := range [][2]string{{"", ""}, {"tailscale0", ""}, {"tailscale0", "100.101.102.103"}, {"wt0", "10.0.0.4"}, {"eth1.20", "172.31.0.9"}, {"ens4", "192.168.1.2"}} {
		p, ok := parsePrograms([]byte(`{"enabled":true,"run_as":["joe"],"private_ports":{"interface":"` + good[0] + `","address":"` + good[1] + `"}}`))
		if !ok || p.PrivatePorts == nil || p.PrivatePorts.Interface != good[0] || p.PrivatePorts.Address != good[1] {
			t.Fatalf("%v: %#v %v", good, p, ok)
		}
	}
	for _, bad := range []string{
		`{"interface":"","address":"10.0.0.4"}`,
		`{"interface":"a b","address":""}`,
		`{"interface":"-eth0","address":""}`,
		`{"interface":"sixteen-letters0","address":""}`,
		`{"interface":"eth0","address":"8.8.8.8"}`,
		`{"interface":"eth0","address":"100.128.0.1"}`,
		`{"interface":"eth0","address":"127.0.0.1"}`,
		`{"interface":"eth0","address":"fd00::1"}`,
		`{"interface":"eth0","address":"::ffff:10.0.0.4"}`,
		`{"interface":"eth0","address":"10.0.0.4/8"}`,
	} {
		p, ok := parsePrograms([]byte(`{"enabled":true,"run_as":["joe"],"private_ports":` + bad + `}`))
		if !ok || !p.Enabled || p.PrivatePorts != nil {
			t.Fatalf("%s: %#v %v", bad, p, ok)
		}
	}
	if p, ok := parsePrograms([]byte(`{"enabled":true,"run_as":["joe"]}`)); !ok || p.PrivatePorts != nil {
		t.Fatalf("absent %#v", p)
	}
}
