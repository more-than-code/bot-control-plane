package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// What the sessions over an SSH relay may use (docs/spec-ssh-relay.md). A
// session's own bounds are not here: the relay's program checks them itself
// (wire.MinMinutes and wire.MaxMinutes).
const (
	relaySessionMinutesName  = "BOT_RELAY_SESSION_MINUTES"
	relayRequestMinutesName  = "BOT_RELAY_REQUEST_MINUTES"
	relayPersonRequestsName  = "BOT_RELAY_PERSON_HOUR_REQUESTS"
	relaySessionCommandsName = "BOT_RELAY_SESSION_COMMANDS"
	relayLogDaysName         = "BOT_RELAY_LOG_DAYS"
	relayHeldHoursName       = "BOT_RELAY_HELD_HOURS"
	relayConnectionsName     = "BOT_RELAY_HOUR_CONNECTIONS"
	relayMessagesName        = "BOT_RELAY_MINUTE_MESSAGES"
	relayMegabytesName       = "BOT_RELAY_MINUTE_MB"
	relayAwayMinutesName     = "BOT_RELAY_TERMINAL_AWAY_MINUTES"

	DefaultRelaySessionMinutes  = 30
	DefaultRelayRequestMinutes  = 60
	DefaultRelayPersonRequests  = 10
	DefaultRelaySessionCommands = 300
	DefaultRelayLogDays         = 90
	DefaultRelayHeldHours       = 24
	DefaultRelayConnections     = 240
	DefaultRelayMessages        = 6000
	DefaultRelayMegabytes       = 30
	DefaultRelayAwayMinutes     = 10
)

func (c *Config) loadRelay(getenv func(string) string) error {
	for _, limit := range []struct {
		name     string
		to       *int
		min, max int
	}{
		{relaySessionMinutesName, &c.RelaySessionMinutes, wire.MinMinutes, wire.MaxMinutes},
		{relayRequestMinutesName, &c.RelayRequestMinutes, 5, 24 * 60},
		{relayPersonRequestsName, &c.RelayPersonRequests, 1, 1000},
		{relaySessionCommandsName, &c.RelaySessionCommands, 1, 10000},
		{relayLogDaysName, &c.RelayLogDays, 1, 3650},
		{relayHeldHoursName, &c.RelayHeldHours, 1, 24 * 30},
		{relayConnectionsName, &c.RelayConnections, 10, 10000},
		{relayMessagesName, &c.RelayMessages, 60, 100000},
		// One message can have a megabyte (wire.MaxMessage), and output comes
		// every second.
		{relayMegabytesName, &c.RelayMegabytes, 15, 10000},
		{relayAwayMinutesName, &c.RelayAwayMinutes, 1, wire.MaxMinutes},
	} {
		v := strings.TrimSpace(getenv(limit.name))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < limit.min || n > limit.max {
			return fmt.Errorf("%s must be a whole number from %d to %d", limit.name, limit.min, limit.max)
		}
		*limit.to = n
	}
	return nil
}
