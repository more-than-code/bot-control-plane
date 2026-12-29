package catalog

import (
	"os"
	"path/filepath"
	"testing"
)

// The entries that demo/README.md tells the owner to create are accepted as
// they are written, and their published ports stay on the host's loopback.
func TestDemoEntries(t *testing.T) {
	for name, memory := range map[string]int{"seat.json": 64, "demo.json": 256} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", "demo", "entries", name))
		if err != nil {
			t.Fatal(err)
		}
		img, err := BuildImage("app", raw, SetKeys{"app": {}}, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(img.Ports) != 1 || img.Ports[0].Public || img.MemoryMB == nil || *img.MemoryMB != memory || img.Healthcheck == nil {
			t.Fatalf("%s: %+v", name, img)
		}
	}
}
