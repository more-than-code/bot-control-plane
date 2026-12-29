package agentws

import (
	"encoding/json"
	"strings"
	"testing"
)

const goodSpecs = `{"machine":"Google Compute Engine","cpu_model":"Intel(R) Xeon(R) CPU @ 2.20GHz","cpus":2,"cpu_mhz":2200,"memory_bytes":2072449024,"os_name":"Debian GNU/Linux 12 (bookworm)","kernel":"6.1.0-28-cloud-amd64","provider":"gcp","region":"australia-southeast1","place":null}`

func TestParseSpecs(t *testing.T) {
	got, ok := parseSpecs(json.RawMessage(goodSpecs))
	if !ok {
		t.Fatal("refused good specs")
	}
	if raw, err := json.Marshal(got); err != nil || string(raw) != goodSpecs {
		t.Fatalf("specs %s %v", raw, err)
	}

	// Absent, null and anything but an object leave the stored specs alone.
	for _, raw := range []string{``, `null`, `[]`, `"x"`, `3`} {
		if _, ok := parseSpecs(json.RawMessage(raw)); ok {
			t.Errorf("accepted %q", raw)
		}
	}

	// A bad field becomes null on its own, and an unknown key is ignored.
	const none = `{"machine":null,"cpu_model":null,"cpus":null,"cpu_mhz":null,"memory_bytes":null,"os_name":null,"kernel":null,"provider":null,"region":null,"place":null}`
	long := `"` + strings.Repeat("x", maxSpecText+1) + `"`
	for _, raw := range []string{
		`{}`, `{"future":{"a":1}}`,
		`{"machine":""}`, `{"machine":7}`, `{"machine":` + long + `}`, `{"machine":"a\nb"}`, `{"machine":"a\u0000b"}`, `{"machine":"a\u202eb"}`, `{"machine":"a\ud800b"}`,
		`{"cpus":0}`, `{"cpus":-1}`, `{"cpus":4097}`, `{"cpus":1.5}`, `{"cpus":"2"}`, `{"cpu_mhz":100001}`,
		`{"provider":"oracle"}`, `{"provider":"AWS"}`, `{"provider":"aws\n"}`, `{"provider":""}`, `{"provider":1}`,
		`{"region":""}`, `{"region":"New Zealand"}`, `{"region":"<b>"}`, `{"region":["x"]}`, `{"region":"` + strings.Repeat("a", 65) + `"}`,
		`{"place":{"city":"Atlantis","country":"XX"}}`,
		`{"memory_bytes":0}`, `{"memory_bytes":-5}`, `{"memory_bytes":1e40}`,
	} {
		got, ok := parseSpecs(json.RawMessage(raw))
		if !ok {
			t.Errorf("%s: whole specs refused", raw)
			continue
		}
		if out, _ := json.Marshal(got); string(out) != none {
			t.Errorf("%s: %s", raw, out)
		}
	}
	got, ok = parseSpecs(json.RawMessage(`{"cpus":0,"kernel":"6.1.0"}`))
	if !ok || got.CPUs != nil || got.Kernel == nil || *got.Kernel != "6.1.0" {
		t.Fatalf("a good field beside a bad one: %#v %v", got, ok)
	}
}
