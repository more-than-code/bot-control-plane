package tools

import (
	"net/url"
	"strconv"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// The links that open a page where the person saves one change that a tool
// proposes (docs/spec-save-pages.md). Each page shows only that change, reads
// what is set now and has one Save; the link itself saves nothing. All of them
// are here, and a test of the console checks that each page exists and stands
// alone (console/tests/save-links.test.ts).

// saveTargetsMax is how many places one page saves to: what Product Kit's save
// card takes (SAVE_TARGETS_MAX), so a longer link would only be refused there.
const saveTargetsMax = 16

// saveLogLimitURL is the page for a limit by age on the logs of one or more
// projects (api-v1 v1.153): days as a number or "off", and hour only when the
// agent gave one, so that each project keeps its own otherwise.
func saveLogLimitURL(api *apiclient.Client, projectIDs []string, days, hour *int) string {
	q := url.Values{"days": {"off"}}
	if days != nil {
		q.Set("days", strconv.Itoa(*days))
	}
	if hour != nil {
		q.Set("hour", strconv.Itoa(*hour))
	}
	for _, id := range projectIDs {
		if !uuidPattern.MatchString(id) {
			return ""
		}
		q.Add("project", id)
	}
	if len(projectIDs) == 0 {
		return ""
	}
	return api.ConsoleURL("/save/log-limit?" + q.Encode())
}

// saveAlertsURL is the page for a host's alert settings, with only the fields
// that differ (api-v1 v1.60): enabled as on or off, and mem, disk and cpu as a
// number or "default".
func saveAlertsURL(api *apiclient.Client, hostID string, current, proposed alertSettings) string {
	if !uuidPattern.MatchString(hostID) {
		return ""
	}
	q := url.Values{}
	if current.AlertsEnabled != proposed.AlertsEnabled {
		q.Set("enabled", onOff(proposed.AlertsEnabled))
	}
	for _, f := range alertFields {
		v := f.get(proposed)
		if sameThreshold(f.get(current), v) {
			continue
		}
		value := "default"
		if v != nil {
			value = strconv.Itoa(*v)
		}
		q.Set(f.link, value)
	}
	if len(q) == 0 {
		return ""
	}
	q.Set("host", hostID)
	return api.ConsoleURL("/save/alerts?" + q.Encode())
}
