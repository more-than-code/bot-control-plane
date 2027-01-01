package audit

// Host sessions through an SSH relay (api-v1 v1.135, docs/spec-ssh-relay.md).
// No row holds the text of a command or its output.
const (
	ActionRelaySet     = "relay.set"
	ActionRelayDelete  = "relay.delete"
	ActionRelayLeft    = "relay.left_hosts_done"
	ActionRelayHostOff = "relay.host_off"
	ActionRelayHostOn  = "relay.host_on"
	ActionRelayConnect = "relay.connect"
	ActionHostSessAsk  = "host_session.request"
	ActionHostSessYes  = "host_session.approve"
	ActionHostSessNo   = "host_session.decline"
	ActionHostSessOpen = "host_session.open"
	ActionHostSessEnd  = "host_session.end"
	ActionHostSessFail = "host_session.fail"
	ActionHostSessCmd  = "host_session.command"
)
