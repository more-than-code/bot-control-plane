package agentws

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
)

var errClosed = errors.New("closed")

type frame struct {
	V         int    `json:"v"`
	Type      string `json:"type"`
	JoinToken string `json:"join_token"`
	// RequestSecret is enroll_request (agent-protocol v1.30).
	RequestSecret    string          `json:"request_secret"`
	Hostname         string          `json:"hostname"`
	AgentVersion     string          `json:"agent_version"`
	OS               string          `json:"os"`
	Arch             string          `json:"arch"`
	AlwaysOn         bool            `json:"always_on"`
	HostID           string          `json:"host_id"`
	CredentialID     string          `json:"credential_id"`
	Services         json.RawMessage `json:"services"`
	ServicesComplete json.RawMessage `json:"services_complete"`
	// ListenerActivity is on a services frame (agent-protocol v1.37).
	ListenerActivity json.RawMessage `json:"listener_activity"`
	Programs         json.RawMessage `json:"programs"`
	// Specs is hello specs (agent-protocol v1.39).
	Specs     json.RawMessage `json:"specs"`
	BatchID   string          `json:"batch_id"`
	Samples   json.RawMessage `json:"samples"`
	TaskID    string          `json:"task_id"`
	State     string          `json:"state"`
	ErrorCode json.RawMessage `json:"error_code"`
	Payload   json.RawMessage `json:"payload"`
	// Files is the host_files_status list (agent-protocol v1.18 item 5).
	Files json.RawMessage `json:"files"`
	// LastUpgrade is hello last_upgrade (agent-protocol v1.20 item 2).
	LastUpgrade json.RawMessage `json:"last_upgrade"`
	// Field is a task_reject bad_spec key name (agent-protocol v1.23).
	Field json.RawMessage `json:"field"`
	// Cause is a task_reject policy_denied cause (agent-protocol v1.33).
	Cause json.RawMessage `json:"cause"`
	// Raw is the whole frame, for handlers that decode a strict shape.
	Raw []byte `json:"-"`
}

type errorFrame struct {
	V         int    `json:"v"`
	Type      string `json:"type"`
	ErrorCode string `json:"error_code"`
	Message   string `json:"message"`
}

type enrolledFrame struct {
	V            int       `json:"v"`
	Type         string    `json:"type"`
	HostID       uuid.UUID `json:"host_id"`
	CredentialID uuid.UUID `json:"credential_id"`
	Credential   string    `json:"credential"`
}

// enrollPendingFrame answers an enroll_request still waiting for approval
// (agent-protocol v1.30).
type enrollPendingFrame struct {
	V                       int    `json:"v"`
	Type                    string `json:"type"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresAt               string `json:"expires_at"`
	Interval                int    `json:"interval"`
}

type helloOKFrame struct {
	V            int        `json:"v"`
	Type         string     `json:"type"`
	HostID       uuid.UUID  `json:"host_id"`
	HeartbeatSec int        `json:"heartbeat_sec"`
	ServerTime   string     `json:"server_time"`
	Config       configBody `json:"config"`
	// Org is the slug of the org that owns the host (agent-protocol
	// v1.32), so the host can show where it was enrolled (DD cfv3).
	Org string `json:"org,omitempty"`
	// PloopDisks says that diskio samples named ploopN are accepted
	// (agent-protocol v1.40): an agent sends them only after reading it.
	PloopDisks bool `json:"ploop_disks"`
}

type configUpdate struct {
	V      int        `json:"v"`
	Type   string     `json:"type"`
	Config configBody `json:"config"`
}

type configBody struct {
	MetricsIntervalSec int         `json:"metrics_interval_sec"`
	ProcessIntervalSec int         `json:"process_interval_sec"`
	HealthChecks       []checkJSON `json:"health_checks"`
	// DockerHealth is sent only when the host advertised programs.docker_health.
	// Older agents refuse unknown config keys, so false is omitted.
	DockerHealth bool `json:"docker_health,omitempty"`
	// AutoActionLines is sent only when the host advertised
	// programs.auto_action_lines (agent-protocol v1.29).
	AutoActionLines bool `json:"auto_action_lines,omitempty"`
	// LogLimits is sent only, and always, when the host advertised
	// programs.log_limits (agent-protocol v1.44).
	LogLimits *LogLimits `json:"log_limits,omitempty"`
}

type checkJSON struct {
	ID              uuid.UUID `json:"id"`
	Service         string    `json:"service"`
	Protocol        string    `json:"protocol"`
	Port            int       `json:"port"`
	Path            *string   `json:"path"`
	IntervalSec     int       `json:"interval_sec"`
	ExpectStatusMin int       `json:"expect_status_min"`
	ExpectStatusMax int       `json:"expect_status_max"`
}

type taskFrame struct {
	V          int       `json:"v"`
	Type       string    `json:"type"`
	TaskID     uuid.UUID `json:"task_id"`
	HostID     uuid.UUID `json:"host_id"`
	Kind       string    `json:"kind"`
	Service    *string   `json:"service"`
	ExpiresAt  string    `json:"expires_at"`
	TimeoutSec int       `json:"timeout_sec"`
	Spec       any       `json:"spec"`
}

func parseFrame(b []byte) (frame, error) {
	var f frame
	if err := json.Unmarshal(b, &f); err != nil {
		return frame{}, err
	}
	if err := validServicesComplete(f.ServicesComplete); err != nil {
		return frame{}, err
	}
	f.Raw = b
	return f, nil
}

// validServicesComplete accepts an absent field and JSON null.
// Any other non-bool fails the frame.
func validServicesComplete(raw json.RawMessage) error {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	var v bool
	return json.Unmarshal(raw, &v)
}

func jsonString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}
