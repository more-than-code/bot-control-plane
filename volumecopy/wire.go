// Package volumecopy is the program in the deploybot-copy image: one of two
// short container runs that copy a project's volume from one host to another
// (docs/spec-volume-copy.md). The old host's container reads the volume, the
// new host's writes it, and they talk to each other over SSH inside a
// WebSocket. The API builds both runs and leads them; this file is what the
// API and the program share.
package volumecopy

import "regexp"

// The run's environment. The API sends the values marked secret as secret
// task values, so the agent redacts them from the log lines it returns.
const (
	EnvSide     = "COPY_SIDE"      // SideOld or SideNew
	EnvID       = "COPY_ID"        // the copy's id
	EnvAPILink  = "COPY_API_LINK"  // where the run asks what to do
	EnvAPIToken = "COPY_API_TOKEN" // secret: works for this side of this copy only
	// EnvPath is the path the run accepts the other side's connection at. It
	// is empty on the side that connects.
	EnvPath         = "COPY_PATH" // secret
	EnvTimeoutSec   = "COPY_TIMEOUT_SEC"
	EnvHeartbeatSec = "COPY_HEARTBEAT_SEC"
	EnvMaxItems     = "COPY_MAX_ITEMS"
	EnvReservePct   = "COPY_RESERVE_PERCENT" // free space to keep, of the volume's size
)

// The two sides.
const (
	SideOld = "old"
	SideNew = "new"
)

const (
	// VolumeDir is where both containers have the volume.
	VolumeDir = "/volume"
	// ListenPort is the container port of the side that accepts the connection.
	ListenPort = 21900
	// MarkerName is the file at the top of a new volume that says that an
	// unfinished copy filled it. It holds the copy's id.
	MarkerName = ".deploybot-copy"
	// PathPrefix is before the random part of the path that the listening side
	// takes the connection at. No project may have a route there.
	PathPrefix = "/.deploybot-copy"
	// TokenHeader carries EnvAPIToken.
	TokenHeader = "Deploybot-Copy-Token"
)

// Do is what the API tells a side to do next.
type Do string

const (
	DoWait    Do = "wait"
	DoConnect Do = "connect" // Answer has the keys, and the address for the side that connects
	DoCopy    Do = "copy"
	DoFinish  Do = "finish" // the outcome is stored: remove the marker and end
	DoEmpty   Do = "empty"  // remove what this copy wrote, then the marker, and end
	DoStop    Do = "stop"   // end, and touch nothing
)

// State is how far a side is.
type State string

const (
	StateStarted State = "started" // Report has the public key
	StateChecked State = "checked" // connected, and the volumes are fit for a copy
	StateCopying State = "copying"
	// StateCopied is the last state before the API decides: of the new side,
	// every file was read back and is equal; of the old side, the volume was
	// looked at again, and Changed counts what differed.
	StateCopied State = "copied"
	StateDone   State = "done" // finished, emptied or stopped as told
	StateFailed State = "failed"
)

// Report is what a side says about itself. The API takes it as data only.
type Report struct {
	State  State  `json:"state"`
	Key    string `json:"key"` // this run's public key, in authorized_keys form
	Reason Reason `json:"reason,omitempty"`
	Counts Counts `json:"counts"`
}

// Valid reports whether r is a report that the program can send.
func (r Report) Valid() bool {
	c := r.Counts
	for _, n := range []int64{c.Items, c.Files, c.Bytes, c.Skipped, c.NotKept, c.Changed} {
		if n < 0 || n > maxCount {
			return false
		}
	}
	return r.State.Rank() > 0 && (r.State == StateFailed) == r.Reason.Valid() && (r.State == StateFailed || r.Reason == "")
}

// maxCount is the largest number that every reader of the JSON keeps exactly.
const maxCount = 1<<53 - 1

// Rank orders the states of a run, which only move forward. It is 0 for
// anything else.
func (s State) Rank() int {
	switch s {
	case StateStarted:
		return 1
	case StateChecked:
		return 2
	case StateCopying:
		return 3
	case StateCopied:
		return 4
	case StateDone, StateFailed:
		return 5
	}
	return 0
}

// Counts never name a file.
type Counts struct {
	Items   int64 `json:"items"` // everything in the volume, its top folder included
	Files   int64 `json:"files"`
	Bytes   int64 `json:"bytes"`
	Skipped int64 `json:"skipped"`  // sockets and pipes, which are not copied
	NotKept int64 `json:"not_kept"` // system attributes that are not copied
	Changed int64 `json:"changed"`  // items that changed while they were copied
}

// Answer is the API's reply to a Report.
type Answer struct {
	Do Do `json:"do"`
	// PeerKey is the other side's public key: the only host key that the
	// connecting side accepts.
	PeerKey string `json:"peer_key,omitempty"`
	// SigningKey is the copy's own signing key, public half: the only one the
	// accepting side trusts.
	SigningKey string `json:"signing_key,omitempty"`
	// Certificate is the connecting side's, signed with that key.
	Certificate string `json:"certificate,omitempty"`
	URL         string `json:"url,omitempty"` // the connecting side's address
}

// Reason says why a run failed. It is one of these fixed words, and the
// program prints nothing else about a failure: a message can hold a file name.
type Reason string

const (
	ReasonConfig      Reason = "config"      // the run's environment is wrong
	ReasonAPI         Reason = "api"         // the API could not be reached
	ReasonAPIRefused  Reason = "api_refused" // the API refused the token
	ReasonConnect     Reason = "connect"     // the other side could not be reached
	ReasonLogin       Reason = "login"       // the two sides did not accept each other
	ReasonClock       Reason = "clock"       // the certificate is not valid by this host's clock
	ReasonLost        Reason = "lost"        // the connection was cut
	ReasonPeer        Reason = "peer"        // the other side ended, or sent what does not belong in a copy
	ReasonNotEmpty    Reason = "not_empty"   // the new volume holds something
	ReasonSpace       Reason = "space"       // not enough free space
	ReasonItems       Reason = "items"       // more items than EnvMaxItems
	ReasonDevice      Reason = "device"      // a device file
	ReasonPostgres    Reason = "postgres"    // a Postgres data folder
	ReasonMarker      Reason = "marker"      // something in the old volume has the marker's name
	ReasonAttributes  Reason = "attributes"  // one item's attributes are too large
	ReasonRead        Reason = "read"        // the volume could not be read
	ReasonWrite       Reason = "write"       // the new volume could not be written
	ReasonUnsupported Reason = "unsupported" // the new host's disk cannot keep an attribute
	ReasonDiffers     Reason = "differs"     // the new volume is not equal to what was sent
	ReasonForeign     Reason = "foreign"     // asked to empty a volume that this copy did not mark
	ReasonTimeout     Reason = "timeout"
	ReasonStopped     Reason = "stopped" // the container was told to stop
)

var reasons = map[Reason]bool{
	ReasonConfig: true, ReasonAPI: true, ReasonAPIRefused: true, ReasonConnect: true, ReasonLogin: true,
	ReasonClock: true, ReasonLost: true, ReasonPeer: true, ReasonNotEmpty: true, ReasonSpace: true,
	ReasonItems: true, ReasonDevice: true, ReasonPostgres: true, ReasonMarker: true, ReasonAttributes: true,
	ReasonRead: true, ReasonWrite: true, ReasonUnsupported: true, ReasonDiffers: true, ReasonForeign: true,
	ReasonTimeout: true, ReasonStopped: true,
}

// Valid reports whether r is one of the words above.
func (r Reason) Valid() bool { return reasons[r] }

// failure is an error with its reason. Error is never printed.
type failure struct {
	reason Reason
	err    error
}

func (f failure) Error() string { return string(f.reason) }
func (f failure) Unwrap() error { return f.err }

func fail(r Reason, err error) error { return failure{r, err} }

var (
	validID   = regexp.MustCompile(`^[a-z0-9-]{8,64}$`)
	validPath = regexp.MustCompile(`^` + regexp.QuoteMeta(PathPrefix) + `/[a-z0-9]{32,64}$`)
)
