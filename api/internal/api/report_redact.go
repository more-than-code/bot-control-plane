package api

import (
	"regexp"
	"strings"
)

// What a person types into a report (api-v1 v1.115) is scrubbed before it is
// sent or stored. The rule for command lines (ingest.RedactCmdline) is not
// used here: it would also cut the word after "password" out of a sentence.

const redacted = "[REDACTED]"

const secretName = `[A-Za-z0-9_.-]*(?:authorization|api[_-]?key|password|passwd|pwd|passphrase|token|secret|credential|private[_-]?key|access[_-]?key)[A-Za-z0-9_.-]*`

var (
	// reportPEM is a key or certificate block, also one that was cut off.
	reportPEM = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?(?:-----END [A-Z0-9 ]+-----|$)`)
	// reportUserinfo is the user name and password in an address.
	reportUserinfo = regexp.MustCompile(`(?i)(\b[a-z][a-z0-9+.-]*://)[^\s/?#]*@`)
	// reportAssigned is NAME=value, "name": "value" and Authorization: Bearer value.
	reportAssigned = regexp.MustCompile(`(?i)(\b` + secretName + `["']?\s*[=:]\s*)(?:(?:bearer|basic)\s+)?("[^"\n]*"|'[^'\n]*'|[^\s,;]+)`)
	// reportNamed is a secret's name with a value after a space, "is" or a flag.
	reportNamed = regexp.MustCompile(`(?i)(\b(?:bearer|` + secretName + `)\s+(?:is\s+)?["']?)([^\s"',;]{6,})`)
	// reportShapes are tokens known by their form.
	reportShapes = regexp.MustCompile(strings.Join([]string{
		`\bgh[pousr]_[A-Za-z0-9]{16,}`, `\bgithub_pat_[A-Za-z0-9_]{16,}`, `\bglpat-[A-Za-z0-9_-]{16,}`,
		`\bxox[a-z]-[A-Za-z0-9-]{10,}`, `\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`, `\bAIza[A-Za-z0-9_-]{30,}`,
		`\b(?:sk|rk|pk)[-_][A-Za-z0-9_-]{16,}`, `\bre_[A-Za-z0-9_]{16,}`, `\bdckr_pat_[A-Za-z0-9_-]{16,}`, `\bnpm_[A-Za-z0-9]{30,}`,
		`\bdd_[a-z]+_[A-Za-z0-9_-]{16,}`, `\bbot_[a-z]+_[A-Za-z0-9_-]{16,}`, `\bAGE-SECRET-KEY-[A-Z0-9]+`,
		`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+\.?[A-Za-z0-9_-]*`,
	}, "|"))
	hasLetter = regexp.MustCompile(`[A-Za-z]`)
	hasDigit  = regexp.MustCompile(`[0-9]`)
)

// redactReport replaces what looks like a secret with [REDACTED].
func redactReport(s string) string {
	s = reportPEM.ReplaceAllString(s, redacted)
	s = reportUserinfo.ReplaceAllString(s, "${1}"+redacted+"@")
	s = reportShapes.ReplaceAllString(s, redacted)
	s = reportAssigned.ReplaceAllString(s, "${1}"+redacted)
	return reportNamed.ReplaceAllStringFunc(s, func(m string) string {
		part := reportNamed.FindStringSubmatch(m)
		// "password field" is a sentence; "password hunter2x" is not.
		if !hasLetter.MatchString(part[2]) || !hasDigit.MatchString(part[2]) || strings.HasPrefix(part[2], redacted) {
			return m
		}
		return part[1] + redacted
	})
}

// reportRoutes are the console's pages, as a report names them. A page that is
// missing here only leaves the page out of a report.
var reportRoutes = []string{
	"/", "/add-email", "/backup-storage/{id}", "/projects", "/projects/{id}", "/orgs/{id}", "/hosts/{id}", "/requests", "/whats-new",
	"/account/apps", "/account/chats", "/account/emails", "/account/help", "/account/passkeys", "/account/profile", "/account/reports", "/account/sign-in",
	"/connect/{id}", "/copy/{id}", "/copy-volume/{id}", "/database/{id}", "/device", "/enroll", "/enroll/{id}", "/fill/{id}", "/fill-file/{id}",
	"/invite/{id}", "/move/{id}", "/oauth/consent", "/remove/{id}", "/restore/{id}", "/setup/{id}", "/unlock/{id}",
	"/feedback-connection", "/help/sign-in", "/server-settings", "/server-settings/{id}", "/users",
}

// reportRoute is the page's pattern, or "" for a page that is not listed: the
// path comes from the browser, and one can hold an id or an invite's token.
func reportRoute(path string) string {
	path, _, _ = strings.Cut(path, "?")
	path, _, _ = strings.Cut(path, "#")
	if len(path) > 1 {
		path = strings.TrimSuffix(path, "/")
	}
	got := strings.Split(path, "/")
	for _, pattern := range reportRoutes {
		want := strings.Split(pattern, "/")
		if len(got) != len(want) {
			continue
		}
		same := true
		for i := range want {
			same = same && (want[i] == got[i] || (want[i] == "{id}" && got[i] != ""))
		}
		if same {
			return pattern
		}
	}
	return ""
}
