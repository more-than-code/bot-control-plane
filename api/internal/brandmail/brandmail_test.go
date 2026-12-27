package brandmail

import (
	"os"
	"strings"
	"testing"

	"github.com/more-than-code/product-kit/server/mail"
)

func TestMessage(t *testing.T) {
	const logo = "/brand/icon-192.png"
	if _, err := os.Stat("../../../console/static" + logo); err != nil {
		t.Fatalf("the console serves no logo: %v", err)
	}
	for origin, src := range map[string]string{
		"https://console.example":  `src="https://console.example` + logo + `"`,
		"https://console.example/": `src="https://console.example` + logo + `"`,
		"http://localhost:8090":    "",
	} {
		m, err := Message(origin, mail.Content{To: "ann@example.com", Subject: "Subject", Text: []string{"Body <b>"}})
		if err != nil {
			t.Fatalf("%s: %v", origin, err)
		}
		if strings.Contains(m.HTML, "<img") != (src != "") || !strings.Contains(m.HTML, src) {
			t.Errorf("%s: wrong logo in %s", origin, m.HTML)
		}
		for _, want := range []string{">Deploybot</td>", "https://deploybot.dev", "support@deploybot.dev", "Sent by Deploybot to ann@example.com", "Body &lt;b&gt;"} {
			if !strings.Contains(m.HTML, want) {
				t.Errorf("%s: no %q", origin, want)
			}
		}
		if !strings.HasPrefix(m.Text, "Body <b>\n\n") {
			t.Errorf("%s: plain text %q", origin, m.Text)
		}
	}
}
