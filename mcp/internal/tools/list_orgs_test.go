package tools

import "testing"

func TestSafeServerURL(t *testing.T) {
	ok := []string{"wss://api.deploybot.dev", "wss://api.deploybot.dev/agent/v1/ws", "ws://127.0.0.1:8090/agent/v1/ws"}
	bad := []string{"", "https://api.example", "wss://", "wss://u:p@h", "wss://h/?q=1", "wss://h/#x", "wss://h/'x", "wss://h/ x", "wss://h/$(id)", "wss://h/`id`", "wss://h/‮"}
	for _, s := range ok {
		if !safeServerURL(s) {
			t.Errorf("refused %q", s)
		}
	}
	for _, s := range bad {
		if safeServerURL(s) {
			t.Errorf("accepted %q", s)
		}
	}
}
