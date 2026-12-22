package catalog

import (
	"strings"
	"testing"
)

// api-v1 v1.83: ports[].private is stored and hashed only when true, so a
// spec written before it keeps its bytes and its hash.
func TestPrivatePortsStoredAndHashed(t *testing.T) {
	build := func(port string) (Image, error) {
		return BuildImage("web", []byte(`{"kind":"service","image":"nginx","ports":[`+port+`]}`), nil, nil)
	}
	plain, err := build(`{"host":8080,"container":80}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"ports":[{"container":80,"host":8080,"public":false}]`; !strings.Contains(SpecJSON(plain), want) || plain.PrivatePorts() {
		t.Fatalf("plain %s", SpecJSON(plain))
	}
	off, err := build(`{"host":8080,"container":80,"private":false}`)
	if err != nil || SpecJSON(off) != SpecJSON(plain) || ImageHash(off, nil) != ImageHash(plain, nil) {
		t.Fatalf("private false %v %s", err, SpecJSON(off))
	}

	private, err := build(`{"host":8080,"container":80,"private":true}`)
	if err != nil || !private.PrivatePorts() {
		t.Fatalf("private %v", err)
	}
	stored := SpecJSON(private)
	if want := `"ports":[{"container":80,"host":8080,"private":true,"public":false}]`; !strings.Contains(stored, want) || !strings.Contains(CanonicalImage(private, nil), want) {
		t.Fatalf("stored %s", stored)
	}
	if ImageHash(private, nil) == ImageHash(plain, nil) {
		t.Fatal("private did not enter the hash")
	}
	back, err := ParseStored([]byte(stored))
	if err != nil || !back.PrivatePorts() || SpecJSON(back) != stored {
		t.Fatalf("round trip %v %s", err, SpecJSON(back))
	}

	for _, bad := range []string{
		`{"host":8080,"container":80,"public":true,"private":true}`,
		`{"host":8080,"container":80,"private":"yes"}`,
	} {
		if _, err := build(bad); err == nil || err.Error() != "invalid ports" {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	// Network "host" publishes nothing, so private has no effect there.
	host, err := BuildImage("web", []byte(`{"kind":"service","image":"nginx","network":"host","ports":[{"host":80,"container":80,"private":true}]}`), nil, nil)
	if err != nil || host.PrivatePorts() {
		t.Fatalf("host network %v", err)
	}
}
