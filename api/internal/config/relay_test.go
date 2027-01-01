package config

import (
	"strings"
	"testing"
)

func TestRelaySettings(t *testing.T) {
	load := func(name, value string) (Config, error) {
		return fromEnv(t, map[string]string{name: value}, false)
	}
	for _, s := range []struct {
		name     string
		read     func(Config) int
		min, max string
		def      int
	}{
		{relaySessionMinutesName, func(c Config) int { return c.RelaySessionMinutes }, "15", "120", 30},
		{relayRequestMinutesName, func(c Config) int { return c.RelayRequestMinutes }, "5", "1440", 60},
		{relayPersonRequestsName, func(c Config) int { return c.RelayPersonRequests }, "1", "1000", 10},
		{relaySessionCommandsName, func(c Config) int { return c.RelaySessionCommands }, "1", "10000", 300},
		{relayLogDaysName, func(c Config) int { return c.RelayLogDays }, "1", "3650", 90},
		{relayHeldHoursName, func(c Config) int { return c.RelayHeldHours }, "1", "720", 24},
		{relayAwayMinutesName, func(c Config) int { return c.RelayAwayMinutes }, "1", "120", 10},
	} {
		if c, err := load(s.name, ""); err != nil || s.read(c) != s.def {
			t.Errorf("%s: default %d, %v", s.name, s.read(c), err)
		}
		if c, err := load(s.name, " 17 "); err != nil || s.read(c) != 17 {
			t.Errorf("%s: 17 reads %d, %v", s.name, s.read(c), err)
		}
		for _, good := range []string{s.min, s.max} {
			if _, err := load(s.name, good); err != nil {
				t.Errorf("%s: %s refused: %v", s.name, good, err)
			}
		}
		for _, bad := range []string{"0", "-1", "x", "1.5", s.max + "0"} {
			if _, err := load(s.name, bad); err == nil || !strings.Contains(err.Error(), s.name) {
				t.Errorf("%s: %q gives %v", s.name, bad, err)
			}
		}
	}
}
