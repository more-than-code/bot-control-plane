package tools

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

const previewCount = 8

// summaryFieldRunes is the longest single field placed in a summary line.
const summaryFieldRunes = 80

// maxPlanRunes is the longest confirmation plan placed in a tool result.
// The plan is the sentence the user must agree to, so it is longer than one field.
const maxPlanRunes = 1024

// maxHealthPlanRunes is the longest set_health_checks plan this tool shows.
// A longer plan is an error, not a shortened sentence. Other tools keep maxPlanRunes.
//
// v1.10 sentence for the case this cap is sized to:
// 10 disabled HTTP checks, port 65535, interval 300,
// each path 512 bytes of " (strconv.Quote = 1026 runes),
// a 64-rune label of " (strconv.Quote = 130),
// a 63-character host, and one redundant-tcp suffix.
//
//	"will set 10 health checks on "                 29
//	quoted label                                    130
//	" (" + host + "): "                              68
//	10 * ("http 65535 " + 1026 + " every 300 s (disabled)")
//	   10 * 1060                                  10600
//	9 * ", "                                         18
//	" (tcp 65535 is redundant with http 65535)"      41
//	total                                         10886
//
// A 10-HTTP set has no tcp row, so an API plan is at most 41 runes shorter.
const maxHealthPlanRunes = 10886

// maxCatalogPlanRunes is the longest catalog-write plan these tools show.
// A longer plan is an error, not a shortened sentence. Run, stop, restart,
// deploy, and rollback keep maxPlanRunes.
//
// Sized to catalogUpdatePlan with every field changed and each limit maxed.
// strconv.Quote of n non-printable bytes is 2+4*n runes (\xNN).
//
//	env, 64 keys, both sides a quoted 4096-byte value     2101954
//	command and entrypoint, 32 args, both sides           2097559
//	files, volumes, secret_env, image, ports, and the rest  78955
//	shared networks, 4 names of 32 on both sides (v1.25)      290
//	head, field separators, and the closing note              145
//	total                                                4278903
const maxCatalogPlanRunes = 4278903

// summaryField replaces controls, format characters, and line or paragraph
// separators with U+FFFD, then caps the result at summaryFieldRunes.
// That keeps bidi overrides and Unicode line breaks out of a summary line.
func summaryField(s string) string {
	return clampField(s, summaryFieldRunes)
}

// clampField is summaryField with an explicit rune cap.
func clampField(s string, max int) string {
	runes := make([]rune, 0, len(s))
	for _, r := range s {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			r = '\uFFFD'
		}
		runes = append(runes, r)
	}
	if max < 1 {
		return ""
	}
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max-1]) + "…"
}

func withPreview(head string, parts []string) string {
	shown := preview(parts)
	if shown == "" {
		return head
	}
	return head + ": " + shown
}

func preview(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	if len(parts) <= previewCount {
		return strings.Join(parts, ", ")
	}
	rest := len(parts) - previewCount
	return strings.Join(parts[:previewCount], ", ") + fmt.Sprintf(", and %d more", rest)
}

// summarizeProjects names each project with the caller's role, "via org"
// when the role comes from the organization, and the organization's name
// when /v1/me lists it.
func summarizeProjects(payload json.RawMessage) string {
	var body struct {
		Orgs []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"orgs"`
		Projects []struct {
			Name  string `json:"name"`
			Role  string `json:"role"`
			OrgID string `json:"org_id"`
			Via   string `json:"via"`
			// Protected is api-v1 v1.103.
			Protected bool `json:"protected"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return "projects"
	}
	orgNames := make(map[string]string, len(body.Orgs))
	for _, o := range body.Orgs {
		orgNames[o.ID] = o.Name
	}
	parts := make([]string, 0, len(body.Projects))
	for _, p := range body.Projects {
		role := summaryField(p.Role)
		switch p.Via {
		case "org":
			role += " via org"
		case "visibility":
			role += ", reading only"
		}
		line := summaryField(p.Name) + " (" + role + ")"
		if name, ok := orgNames[p.OrgID]; ok && p.OrgID != "" {
			line += " in " + summaryField(name)
		}
		if p.Protected {
			line += ", protected"
		}
		parts = append(parts, line)
	}
	return withPreview(fmt.Sprintf("%d projects", len(body.Projects)), parts)
}

func summarizeOrgs(payload json.RawMessage) string {
	var body struct {
		Orgs []struct {
			Name string `json:"name"`
			Role string `json:"role"`
			// Personal is api-v1 v1.126.
			Personal bool `json:"personal"`
		} `json:"orgs"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return "orgs"
	}
	parts := make([]string, 0, len(body.Orgs))
	for _, o := range body.Orgs {
		role := summaryField(o.Role)
		if o.Personal {
			role = "own account"
		}
		parts = append(parts, summaryField(o.Name)+" ("+role+")")
	}
	return withPreview(fmt.Sprintf("%d orgs", len(body.Orgs)), parts)
}

// hostAccessPreview is how many project grants an org host line names.
const hostAccessPreview = 3

// summarizeHosts reads access_level in a project's list (v1.24) and the
// access list in an org's list. The API omits access for delegated sessions
// (v1.24 item 1), which is what MCP uses, so an absent list adds nothing; only
// a present, empty list says "no project access".
func summarizeHosts(payload json.RawMessage, org bool) string {
	var body struct {
		Items []struct {
			Name        string `json:"name"`
			Status      string `json:"status"`
			AccessLevel string `json:"access_level"`
			// api-v1 v1.34 item 2: the agent update hint.
			UpdateAvailable    bool   `json:"update_available"`
			LatestAgentVersion string `json:"latest_agent_version"`
			// api-v1 v1.48 item 4: upgrades from Deploybot.
			AgentUpgradeAllowed *bool `json:"agent_upgrade_allowed"`
			AgentUpgrade        *struct {
				To     string `json:"to"`
				State  string `json:"state"`
				Reason string `json:"reason"`
			} `json:"agent_upgrade"`
			Access *[]struct {
				ProjectName string `json:"project_name"`
				Level       string `json:"level"`
			} `json:"access"`
			Edge *struct {
				Enabled bool   `json:"enabled"`
				Status  string `json:"status"`
			} `json:"edge"`
			Programs *struct {
				Edge *struct {
					Enabled bool `json:"enabled"`
				} `json:"edge"`
				SharedNetworks []struct {
					Name   string `json:"name"`
					Subnet string `json:"subnet"`
				} `json:"shared_networks"`
				PrivatePorts struct {
					Address string `json:"address"`
				} `json:"private_ports"`
			} `json:"programs"`
		} `json:"items"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return "hosts"
	}
	parts := make([]string, 0, len(body.Items))
	for _, h := range body.Items {
		line := summaryField(h.Name) + " " + summaryField(h.Status)
		switch {
		case org && h.Access == nil:
			// Not sent to this session: say nothing about access.
		case org && len(*h.Access) == 0:
			line += " (no project access)"
		case org:
			grants := make([]string, 0, hostAccessPreview)
			for i, a := range *h.Access {
				if i == hostAccessPreview {
					grants = append(grants, fmt.Sprintf("%d more", len(*h.Access)-hostAccessPreview))
					break
				}
				grants = append(grants, summaryField(a.ProjectName)+" "+summaryField(a.Level))
			}
			line += " (access: " + strings.Join(grants, ", ") + ")"
		case h.AccessLevel != "":
			line += " (" + summaryField(h.AccessLevel) + ")"
		}
		if h.UpdateAvailable && h.LatestAgentVersion != "" {
			// An API before v1.48 sends no flag: say nothing about how.
			how := ""
			switch {
			case h.AgentUpgradeAllowed == nil:
			case *h.AgentUpgradeAllowed:
				how = "; upgrade_agent can install it"
			default:
				how = "; upgrades from Deploybot are off on this host"
			}
			line += " (agent update available: " + summaryField(h.LatestAgentVersion) + how + ")"
		}
		if u := h.AgentUpgrade; u != nil && u.State != "" {
			text := "agent upgrade to " + summaryField(u.To) + " " + summaryField(u.State)
			if u.Reason != "" {
				text += " (" + summaryField(u.Reason) + ")"
			}
			line += " (" + text + ")"
		}
		// api-v1 v1.25 item 6: the shared networks the API showed this caller.
		if h.Programs != nil && len(h.Programs.SharedNetworks) > 0 {
			nets := make([]string, 0, len(h.Programs.SharedNetworks))
			for _, n := range h.Programs.SharedNetworks {
				nets = append(nets, summaryField(n.Name)+" "+summaryField(n.Subnet))
			}
			line += " (shared networks: " + strings.Join(nets, ", ") + ")"
		}
		// api-v1 v1.83: where another host reaches this one's private ports.
		if h.Programs != nil && h.Programs.PrivatePorts.Address != "" {
			line += " (private address: " + summaryField(h.Programs.PrivatePorts.Address) + ")"
		}
		// api-v1 v1.35: the host's Deploybot edge (routes go live only where it is on).
		switch {
		case h.Edge != nil && h.Edge.Enabled:
			line += " (edge on, " + summaryField(h.Edge.Status) + ")"
		case h.Programs != nil && h.Programs.Edge != nil && h.Programs.Edge.Enabled:
			line += " (edge off)"
		}
		parts = append(parts, line)
	}
	return withPreview(fmt.Sprintf("%d hosts", len(body.Items)), parts)
}

// portServiceName is the discovered name the v1.2 label rewrites.
var portServiceName = regexp.MustCompile(`^port-(\d+)$`)

// serviceLabel applies the v1.2 rule: display_name, else name, unless name
// is port-<n>, which becomes "port <n> · <owner_user>" (or "port <n>").
func serviceLabel(displayName, name, ownerUser string) string {
	if displayName != "" {
		return summaryField(displayName)
	}
	m := portServiceName.FindStringSubmatch(name)
	if m == nil {
		return summaryField(name)
	}
	if ownerUser == "" {
		return "port " + summaryField(m[1])
	}
	return "port " + summaryField(m[1]) + " · " + summaryField(ownerUser)
}

func summarizeServices(payload json.RawMessage, project bool) string {
	var body struct {
		Items []struct {
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
			OwnerUser   string `json:"owner_user"`
			Entry       string `json:"catalog_entry"`
			HostName    string `json:"host_name"`
			Health      struct {
				Status string  `json:"status"`
				Source *string `json:"source"`
			} `json:"health"`
			GoneAt *string `json:"gone_at"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
		Total      *int    `json:"total"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return "services"
	}
	n := len(body.Items)
	if project && body.Total != nil {
		n = *body.Total
	}
	head := fmt.Sprintf("%d services", n)
	if project {
		if body.NextCursor != nil && *body.NextCursor != "" {
			head += ", more pages"
		} else {
			head += ", no more pages"
		}
	}
	items := body.Items
	if len(items) > maxListItems {
		items = items[:maxListItems]
	}
	lines := make([]string, 0, len(items)+1)
	lines = append(lines, head)
	for _, s := range items {
		status := summaryField(s.Health.Status)
		if status == "" {
			status = "unknown"
		}
		if s.Name == "" { // an answer marked limited (api-v1 v1.126)
			s.Name = s.Entry
		}
		line := serviceLabel(s.DisplayName, s.Name, s.OwnerUser) + " " + status
		if s.Health.Source != nil && *s.Health.Source == "docker" {
			line += " (Docker health)"
		}
		host := summaryField(s.HostName)
		if project && host != "" {
			line += " " + host
		}
		// A non-empty gone_at is when the host stopped reporting the service.
		// Null stays off the line; the health status is still the status.
		if s.GoneAt != nil && *s.GoneAt != "" {
			line += " (gone_at " + summaryField(*s.GoneAt) + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func summarizeMetrics(metric string, payload json.RawMessage) string {
	var body struct {
		Series []struct {
			Points []json.RawMessage `json:"points"`
		} `json:"series"`
	}
	_ = json.Unmarshal(payload, &body)
	points := 0
	for _, s := range body.Series {
		points += len(s.Points)
	}
	return fmt.Sprintf("%s: %d series, %d points", summaryField(metric), len(body.Series), points)
}

func summarizeProcesses(payload json.RawMessage) string {
	var body struct {
		SampledAt string `json:"sampled_at"`
		Items     []struct {
			ProcessName string `json:"process_name"`
		} `json:"items"`
	}
	_ = json.Unmarshal(payload, &body)
	names := make([]string, 0, len(body.Items))
	for _, item := range body.Items {
		names = append(names, summaryField(item.ProcessName))
	}
	head := fmt.Sprintf("%d processes", len(body.Items))
	if body.SampledAt != "" {
		head += " at " + summaryField(body.SampledAt)
	}
	return withPreview(head, names)
}

func summarizeHealth(payload json.RawMessage) string {
	var body struct {
		Items []struct {
			Protocol string `json:"protocol"`
		} `json:"items"`
	}
	_ = json.Unmarshal(payload, &body)
	docker := 0
	for _, item := range body.Items {
		if item.Protocol == "docker" {
			docker++
		}
	}
	text := fmt.Sprintf("%d health results", len(body.Items))
	if docker > 0 {
		text += fmt.Sprintf(", %d from Docker health", docker)
	}
	return text
}

func summarizeSnapshot(payload json.RawMessage) string {
	var body struct {
		SampledAt  string  `json:"sampled_at"`
		CPUPercent float64 `json:"cpu_percent"`
	}
	if err := json.Unmarshal(payload, &body); err != nil || body.SampledAt == "" {
		return "host snapshot"
	}
	return fmt.Sprintf("snapshot at %s, cpu %.4g%%", summaryField(body.SampledAt), body.CPUPercent)
}

func summarizeProbe(payload json.RawMessage) string {
	var body struct {
		Service   string `json:"service"`
		Protocol  string `json:"protocol"`
		Port      int    `json:"port"`
		Result    string `json:"result"`
		LatencyMS int    `json:"latency_ms"`
	}
	if err := json.Unmarshal(payload, &body); err != nil || body.Result == "" {
		return "probe result"
	}
	return fmt.Sprintf("probe %s %s:%d (%s) %dms", summaryField(body.Result), summaryField(body.Protocol), body.Port, summaryField(body.Service), body.LatencyMS)
}

func summarizeCatalog(payload json.RawMessage) string {
	var body struct {
		Items []struct {
			Name      string `json:"name"`
			Kind      string `json:"kind"`
			ImageKind string `json:"image_kind"`
		} `json:"items"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return "catalog"
	}
	parts := make([]string, 0, len(body.Items))
	for _, item := range body.Items {
		label := summaryField(item.Kind)
		if item.ImageKind != "" {
			label += " " + summaryField(item.ImageKind)
		}
		parts = append(parts, summaryField(item.Name)+" ("+label+")")
	}
	return withPreview(fmt.Sprintf("%d catalog entries", len(body.Items)), parts)
}

func summarizeProgramStatus(payload json.RawMessage) string {
	var body struct {
		Unit        string `json:"unit"`
		ActiveState string `json:"active_state"`
		SubState    string `json:"sub_state"`
		MainPID     *int   `json:"main_pid"`
	}
	if err := json.Unmarshal(payload, &body); err != nil || (body.Unit == "" && body.ActiveState == "") {
		return "program status"
	}
	head := summaryField(body.Unit)
	if head == "" {
		head = "program"
	}
	if body.ActiveState != "" {
		head += " " + summaryField(body.ActiveState)
	}
	if body.SubState != "" {
		head += " (" + summaryField(body.SubState) + ")"
	}
	if body.MainPID != nil {
		head += fmt.Sprintf(" pid %d", *body.MainPID)
	}
	return head
}

func summarizeProgramLogs(payload json.RawMessage) string {
	var body struct {
		Unit      string   `json:"unit"`
		Container string   `json:"container"`
		Lines     []string `json:"lines"`
		Truncated bool     `json:"truncated"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return "program logs"
	}
	head := fmt.Sprintf("%d log lines", len(body.Lines))
	name := body.Unit
	if name == "" {
		name = body.Container
	}
	if name != "" {
		head += " for " + summaryField(name)
	}
	if body.Truncated {
		head += ", log truncated by the host"
	}
	return head
}

func summarizeEntryStatus(payload json.RawMessage) string {
	if s, ok := summarizeImageStatus(payload); ok {
		return s
	}
	return summarizeProgramStatus(payload)
}

func summarizeActed(payload json.RawMessage) string {
	if s, ok := summarizeImageDeploy(payload); ok {
		return s
	}
	return summarizeEntryStatus(payload)
}

// digestShortHex is the hex length shown in text. The structured digest stays
// the full sha256 value so rollback_entry can take it.
const digestShortHex = 12

func shortDigest(d string) string {
	const prefix = "sha256:"
	if strings.HasPrefix(d, prefix) && len(d) == len(prefix)+64 && digestHex(d[len(prefix):]) {
		return prefix + d[len(prefix):len(prefix)+digestShortHex]
	}
	return summaryField(d)
}

func digestHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

const deployLogPreview = 3

// historyReasonRunes caps a reason on a deploy_entry history line.
const historyReasonRunes = 160

// deployOutcomeOK is a deploy or rollback that needs no follow-up. An
// empty outcome is not a deploy result.
func deployOutcomeOK(outcome string) bool {
	return outcome == "" || outcome == "succeeded" || outcome == "unchanged"
}

// imageStateOK is ImageStatus.state, plus v1.8.1 "unknown" for a deploy or
// rollback whose task ran past its budget. An empty string is not a state.
func imageStateOK(state string) bool {
	switch state {
	case "running", "exited", "created", "paused", "restarting", "dead", "missing", "unknown":
		return true
	default:
		return false
	}
}

func summarizeImageDeploy(payload json.RawMessage) (string, bool) {
	var body struct {
		Deploy struct {
			Outcome  string `json:"outcome"`
			Digest   string `json:"digest"`
			ExitCode *int   `json:"exit_code"`
			Reason   string `json:"reason"`
		} `json:"deploy"`
		Status struct {
			State string `json:"state"`
		} `json:"status"`
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return "", false
	}
	if body.Deploy.Outcome == "" && body.Deploy.Digest == "" {
		return "", false
	}
	var b strings.Builder
	if body.Deploy.Outcome != "" {
		b.WriteString(summaryField(body.Deploy.Outcome))
	}
	// v1.8.1: a timed-out deploy or rollback reports state unknown.
	// Other listed states stay off this line so a success summary is unchanged.
	if imageStateOK(body.Status.State) && body.Status.State == "unknown" {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString("unknown")
	}
	if body.Deploy.Digest != "" {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(shortDigest(body.Deploy.Digest))
	}
	if body.Deploy.ExitCode != nil {
		fmt.Fprintf(&b, " exit %d", *body.Deploy.ExitCode)
	}
	// api-v1 v1.47: why it did not succeed, and where to read more later.
	if body.Deploy.Reason != "" {
		b.WriteString("\nreason: ")
		b.WriteString(clampField(redactText(body.Deploy.Reason), deployReasonRunes))
	}
	if !deployOutcomeOK(body.Deploy.Outcome) {
		b.WriteString("\n")
		b.WriteString(deployHistoryHint)
	}
	lines := body.Lines
	if len(lines) > deployLogPreview {
		lines = lines[len(lines)-deployLogPreview:]
	}
	for _, line := range lines {
		b.WriteByte('\n')
		b.WriteString(summaryField(redactText(line)))
	}
	return b.String(), true
}

func summarizeImageStatus(payload json.RawMessage) (string, bool) {
	var body struct {
		Container    *string `json:"container"`
		State        string  `json:"state"`
		ExitCode     *int    `json:"exit_code"`
		RestartCount *int    `json:"restart_count"`
		Digest       *string `json:"digest"`
		Unit         string  `json:"unit"`
		ActiveState  string  `json:"active_state"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return "", false
	}
	if body.Unit != "" || body.ActiveState != "" || !imageStateOK(body.State) {
		return "", false
	}
	name := "image"
	if body.Container != nil && *body.Container != "" {
		name = summaryField(*body.Container)
	}
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(summaryField(body.State))
	if body.Digest != nil && *body.Digest != "" {
		b.WriteByte(' ')
		b.WriteString(shortDigest(*body.Digest))
	}
	if body.ExitCode != nil {
		fmt.Fprintf(&b, " exit %d", *body.ExitCode)
	}
	if body.RestartCount != nil {
		fmt.Fprintf(&b, " restarts %d", *body.RestartCount)
	}
	return b.String(), true
}

func historyLines(payload json.RawMessage) string {
	var body struct {
		History []struct {
			Digest  string `json:"digest"`
			Outcome string `json:"outcome"`
			Time    string `json:"time"`
			EndsBy  string `json:"ends_by"`
			Reason  string `json:"reason"`
		} `json:"history"`
	}
	if err := json.Unmarshal(payload, &body); err != nil || len(body.History) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nrecent deploys:")
	for _, item := range body.History {
		b.WriteByte('\n')
		if item.Outcome == "in_flight" {
			// A running deploy, rollback or remove: no digest yet.
			b.WriteString("running since ")
			b.WriteString(summaryField(item.Time))
			if item.EndsBy != "" {
				b.WriteString(", ends by ")
				b.WriteString(summaryField(item.EndsBy))
			}
			continue
		}
		b.WriteString(shortDigest(item.Digest))
		if item.Outcome != "" {
			b.WriteByte(' ')
			b.WriteString(summaryField(item.Outcome))
		}
		if item.Time != "" {
			b.WriteByte(' ')
			b.WriteString(summaryField(item.Time))
		}
		if item.Reason != "" {
			b.WriteString(": ")
			b.WriteString(clampField(redactText(item.Reason), historyReasonRunes))
		}
	}
	return b.String()
}
