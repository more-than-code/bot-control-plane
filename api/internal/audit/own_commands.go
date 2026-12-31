package audit

// Single approved commands on Deploybot's own server (api-v1 v1.145,
// docs/spec-ssh-own-server.md). No row holds the text of a command or its
// output.
const (
	ActionHostCmdAsk    = "host_command.request"
	ActionHostCmdYes    = "host_command.approve"
	ActionHostCmdNo     = "host_command.decline"
	ActionHostCmdRun    = "host_command.run" // it started, ended, failed or was lost
	ActionHostCmdSend   = "host_command.send"
	ActionHostCmdDelete = "host_command.delete"
)
