package tools

import (
	"fmt"
	"slices"
	"strings"
)

// The readiness fixes that one approval link covers (docs/spec-save-pages.md):
// check_readiness names the whole propose_setup call, one per host, instead of
// a link to a page of the console where the person looks for the change.

// setupActions are the fixes that propose_setup asks the person for.
var setupActions = map[string]bool{
	"grant_deploy_access": true, "host_policy_snippet": true, "allow_project": true,
	"allow_edge": true, "turn_on_edge": true, "assign_domain": true,
}

func actionOf(fix map[string]any) string { s, _ := fix["action"].(string); return s }

// setupAsk is what one propose_setup call asks for: one host's steps, a
// domain name, or both.
type setupAsk struct {
	access, project, edgeOn  bool
	images                   []string
	org, domainID, domainPat string
	rows                     []int
}

// setupCalls is, per fix, the propose_setup call that covers it, or "". The
// open fixes of one host share a call, and with one host the domain joins it.
// A host policy only its root can change (managed false) is in no call, except
// the edge: it can be turned on ahead of the root's line.
func setupCalls(fixes []map[string]any, open []bool, projectID string, orgID func() string) []string {
	hosts := map[string]*setupAsk{}
	var order []string
	var domains []*setupAsk
	for i, fix := range fixes {
		if !open[i] || !setupActions[actionOf(fix)] {
			continue
		}
		str := func(k string) string { s, _ := fix[k].(string); return s }
		if actionOf(fix) == "assign_domain" {
			if str("org_id") != "" && str("domain_id") != "" && str("pattern") != "" {
				domains = append(domains, &setupAsk{org: str("org_id"), domainID: str("domain_id"), domainPat: str("pattern"), rows: []int{i}})
			}
			continue
		}
		host := str("host_id")
		ask := setupAsk{}
		if hosts[host] != nil {
			ask = *hosts[host]
		}
		rootOnly := fix["managed"] == false
		switch {
		case host == "":
			continue
		case actionOf(fix) == "grant_deploy_access":
			ask.access = true
		case actionOf(fix) == "allow_edge" || actionOf(fix) == "turn_on_edge":
			ask.edgeOn = true
		case rootOnly:
			continue
		case actionOf(fix) == "allow_project":
			ask.project = true
		case str("image_pattern") == "":
			continue
		case !slices.Contains(ask.images, str("image_pattern")):
			ask.images = append(ask.images, str("image_pattern"))
		}
		if hosts[host] == nil {
			order = append(order, host)
		}
		ask.rows = append(ask.rows, i)
		hosts[host] = &ask
	}
	if len(order) == 1 && len(domains) > 0 {
		one, domain := hosts[order[0]], domains[0]
		one.org, one.domainID, one.domainPat = domain.org, domain.domainID, domain.domainPat
		one.rows = append(one.rows, domain.rows...)
		domains = domains[1:]
	}
	calls := make([]string, len(fixes))
	for _, host := range order {
		ask := hosts[host]
		if ask.org == "" {
			ask.org = orgID()
		}
		ask.write(calls, host, projectID)
	}
	for _, domain := range domains {
		domain.write(calls, "", projectID)
	}
	return calls
}

func (a *setupAsk) write(calls []string, host, projectID string) {
	org := a.org
	if org == "" {
		org = "(the project's, from list_projects)"
	}
	args := []string{"org_id " + org, "project_id " + projectID}
	if host != "" {
		args = append(args, "host_id "+host)
	}
	if a.access {
		args = append(args, "access deploy")
	}
	if len(a.images) > 0 {
		args = append(args, "images "+strings.Join(a.images, ", "))
	}
	if a.project {
		args = append(args, "allow_project true")
	}
	if a.edgeOn {
		args = append(args, "edge_on true")
	}
	if a.domainID != "" {
		args = append(args, "domain_id "+a.domainID, "domain_pattern "+a.domainPat)
	}
	last := len(args) - 1
	call := fmt.Sprintf("call propose_setup with %s and %s, and post its link: the person approves it all on one page. Needs an owner or admin of the organization; if they are not one, an owner or admin has to ask for it.",
		strings.Join(args[:last], ", "), args[last])
	for _, row := range a.rows {
		calls[row] = call
	}
}

// setupStep is the next move for a fix that propose_setup covers: the call,
// and what is left for the host's root.
func setupStep(fix map[string]any, call, projectID, entry string) string {
	str := func(k string) string { s, _ := fix[k].(string); return s }
	const again = " Then run check_readiness again."
	if call == "" && fix["managed"] != false && actionOf(fix) != "host_policy_snippet" {
		return "call propose_setup for this project, and post its link: an owner or admin of the organization approves it." + again
	}
	root := ""
	switch actionOf(fix) {
	case "host_policy_snippet":
		root = fmt.Sprintf("call host_policy_snippet with project_id %s, entry %s and host_id %s, and show the person the snippet; the host's root applies it (Deploybot never edits runner.toml).", projectID, entry, str("host_id"))
	case "allow_project":
		root = fmt.Sprintf("the host's root adds %s to projects in /etc/bot-agent/runner.toml (host_policy_snippet shows the lines for an image entry); tell the person.", str("project"))
	case "allow_edge":
		root = "the host's root adds edge = true to /etc/bot-agent/runner.toml; tell the person, or use another host."
	}
	switch {
	case root == "" || fix["managed"] == true && call != "":
		return call + again
	case call == "":
		return root + again
	case fix["managed"] == false:
		return root + " And " + call + again
	}
	return call + " If a step comes back needs_root, " + root + again
}
