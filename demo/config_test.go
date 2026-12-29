package demo

import (
	"strings"
	"testing"
)

func goodEnv() map[string]string {
	return map[string]string{
		"DEMO_PUBLIC_ORIGIN": "https://Demo.example.com/", "DEMO_SEAT_DOMAIN": "demo.example.com",
		"DEMO_API_ORIGIN": "https://api.example.com", "DEMO_MCP_ORIGIN": "https://mcp.example.com",
		"DEMO_HOST_ID":  "11111111-1111-4111-8111-111111111111",
		"DEMO_IMAGE_V1": digestOf("1"), "DEMO_IMAGE_V2": digestOf("2"), "DEMO_IMAGE_BROKEN": digestOf("b"),
		"DEMO_TOKEN_FILE": "/data/token.json", "DEMO_TURNSTILE_SITE_KEY": "site", "DEMO_TURNSTILE_SECRET": "very-hidden",
		"DEMO_TRUSTED_PROXIES": "10.0.0.0/8", "DEMO_OPEN": "true",
	}
}

func TestConfig(t *testing.T) {
	env := goodEnv()
	cfg, err := configFrom(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicOrigin != "https://demo.example.com" || cfg.MCPResource != "https://mcp.example.com/mcp" || cfg.Listen != defaultListen || !cfg.Open {
		t.Fatalf("%+v", cfg)
	}
	if got := cfg.image(v2); got != "ghcr.io/more-than-code/deploybot-demo-app@"+digestOf("2") {
		t.Fatal(got)
	}
	if cfg.versionOf(digestOf("b")) != broken || cfg.versionOf(digestOf("9")) != "" || cfg.versionOf("") != "" {
		t.Fatal("versionOf")
	}
}

func TestConfigNamesWhatIsWrong(t *testing.T) {
	for name, value := range map[string]string{
		"DEMO_PUBLIC_ORIGIN": "http://demo.example.com", "DEMO_API_ORIGIN": "https://api.example.com/v1", "DEMO_MCP_ORIGIN": "",
		"DEMO_SEAT_DOMAIN": "https://demo.example.com", "DEMO_HOST_ID": "host", "DEMO_IMAGE_V1": "v1",
		"DEMO_IMAGE_V2": digestOf("1"), "DEMO_TOKEN_FILE": "", "DEMO_TURNSTILE_SECRET": "", "DEMO_TRUSTED_PROXIES": "", "DEMO_ASK": "no", "DEMO_CHAT_DAY_USD": "five",
		"DEMO_VISITS_DAY": "-1", "DEMO_VISITS_HOUR": "-90", "DEMO_JOINS_HOUR": "100001",
	} {
		env := goodEnv()
		env[name] = value
		_, err := configFrom(func(k string) string { return env[k] })
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%q: %v", name, value, err)
		} else if strings.Contains(err.Error(), "very-hidden") || value != "" && strings.Contains(err.Error(), value) {
			t.Errorf("the error shows a value: %v", err)
		}
	}
}

func TestOnlyTheWordTrueOpensTheDemo(t *testing.T) {
	for _, value := range []string{"", "false", "TRUE", "1", "yes"} {
		env := goodEnv()
		env["DEMO_OPEN"] = value
		cfg, err := configFrom(func(k string) string { return env[k] })
		if err != nil || cfg.Open {
			t.Errorf("DEMO_OPEN=%q: open=%v err=%v", value, cfg.Open, err)
		}
	}
}

func TestTheChatIsOffWithoutItsKey(t *testing.T) {
	env := goodEnv()
	cfg, err := configFrom(func(k string) string { return env[k] })
	if err != nil || cfg.chatKey != "" || cfg.ChatModel != defaultModel {
		t.Fatalf("%q %v", cfg.ChatModel, err)
	}
	env["DEMO_CHAT_API_KEY"], env["DEMO_CHAT_MODEL"] = " a-key\n", "another"
	if cfg, err = configFrom(func(k string) string { return env[k] }); err != nil || cfg.chatKey != "a-key" || cfg.ChatModel != "another" {
		t.Fatal(err)
	}
}

func TestTheChatsBudgetIsASetting(t *testing.T) {
	for value, want := range map[string]int64{"": 5_000_000, "2.50": 2_500_000, "$7": 7_000_000, "0": 0, "-5": -1, "1e1": -1, "2,50": -1} {
		env := goodEnv()
		env["DEMO_CHAT_DAY_USD"] = value
		cfg, err := configFrom(func(k string) string { return env[k] })
		if want < 0 && err == nil || want >= 0 && (err != nil || cfg.ChatDay != want) {
			t.Errorf("%q: %d %v", value, cfg.ChatDay, err)
		}
	}
}

func TestTheLimitsOnVisitsAreSettings(t *testing.T) {
	env := goodEnv()
	cfg, err := configFrom(func(k string) string { return env[k] })
	if err != nil || cfg.VisitsDay != 10 || cfg.VisitsHour != 90 || cfg.JoinsHour != 20 {
		t.Errorf("unset: %d %d %d %v", cfg.VisitsDay, cfg.VisitsHour, cfg.JoinsHour, err)
	}
	env["DEMO_VISITS_DAY"], env["DEMO_VISITS_HOUR"], env["DEMO_JOINS_HOUR"] = "3", " 40 ", "5"
	cfg, err = configFrom(func(k string) string { return env[k] })
	if err != nil || cfg.VisitsDay != 3 || cfg.VisitsHour != 40 || cfg.JoinsHour != 5 {
		t.Errorf("set: %d %d %d %v", cfg.VisitsDay, cfg.VisitsHour, cfg.JoinsHour, err)
	}
}
