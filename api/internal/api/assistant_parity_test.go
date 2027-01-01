package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/toolparity"
)

// Why the support agent has no tool for something MCP can do (D13 and D14 of
// docs/spec-support-agent.md).
const (
	gapEnvSet  = "a new env set mostly holds secrets, and deleting one takes them away: the assistant shows a button to the console page"
	gapConfirm = "only the person confirms: no tool of the assistant carries out a change"
	gapSetup   = "setting up something new or a host's agent, which the assistant leaves to the console (D6)"
	gapRequest = "a request to approve something is made and read by the person's own AI agent"
	gapSecret  = "it names files, env sets' keys or logins, which the support agent never reads"
	gapDeep    = "more detail than troubleshooting has needed so far"
	gapSession = "it belongs to a session on a host that the person's own AI agent asked for (docs/spec-ssh-relay.md)"
	gapAnswer  = "the note in the chat says how the assistant's own request ended"
	gapStorage = "SQL stays with the person's own AI agent, and a restore test runs by itself every week"
)

var assistantParity = func() []toolparity.Row {
	rows := []toolparity.Row{
		{Action: "see the organizations and projects", Agent: []string{"list_projects"}, MCP: []string{"list_projects", "list_orgs"}, Note: "one call for both"},
		{Action: "see the hosts", Agent: []string{"list_hosts"}, MCP: []string{"list_hosts"}},
		{Action: "see the services and catalog entries", Agent: []string{"list_services"}, MCP: []string{"list_services", "list_catalog"}, Note: "one call for both, without the rest of an entry's spec"},
		{Action: "see the deploys", Agent: []string{"deploy_history"}, MCP: []string{"deploy_history"}, Note: "deploy_detail has the end of the log"},
		{Action: "see one deploy with its log", Agent: []string{toolDeployDetail}, MCP: []string{"deploy_history"}},
		{Action: "read a catalog entry", Agent: []string{"get_entry"}, MCP: []string{"get_catalog_entry"}, Note: "without its command, files and env keys; of its volumes the names"},
		{Action: "see how an entry runs", Agent: []string{"entry_status"}, MCP: []string{"entry_status"}},
		{Action: "read an entry's log", Agent: []string{toolEntryLogs}, MCP: []string{"entry_logs"}, Note: "60 lines, twice in an answer at most"},
		{Action: "see the health checks' results", Agent: []string{"health_history"}, MCP: []string{"service_health_history"}},
		{Action: "see an image's versions", Agent: []string{"list_image_versions"}, MCP: []string{"list_image_tags"}},
		{Action: "see the web addresses", Agent: []string{"list_routes"}, MCP: []string{"list_routes"}, Note: "hostname, entry and port"},
		{Action: "see the problems", Agent: []string{"list_problems"}, MCP: []string{"list_problems"}},
		{Action: "check readiness", Agent: []string{"check_readiness"}, MCP: []string{"check_readiness"}, Note: "each check's name and result, not its message, which names env keys and files"},
		{Action: "report a problem", Agent: []string{feedback.ToolPropose}, MCP: []string{feedback.ToolSend}, Note: "the person sends the card"},
		{Action: "see the person's own reports", Agent: []string{"list_my_reports"}, Gap: "titles and dates only, so the assistant does not draft the same report twice; the reports are in the console"},
		{Action: "deploy", Agent: []string{"prepare_deploy"}, MCP: []string{"deploy_entry"}, Note: "a card the person confirms, as the next five; without force"},
		{Action: "roll back", Agent: []string{"prepare_rollback"}, MCP: []string{"rollback_entry"}, Note: "by the id of a deploy, not a digest"},
		{Action: "restart", Agent: []string{"prepare_restart"}, MCP: []string{"restart_entry"}},
		{Action: "stop", Agent: []string{"prepare_stop"}, MCP: []string{"stop_entry"}},
		{Action: "run", Agent: []string{"prepare_run"}, MCP: []string{"run_entry"}},
		{Action: "change an entry's version", Agent: []string{"prepare_image_version"}, MCP: []string{"set_entry_image"}, Note: "the tag or digest, never the repository"},
		{Action: "create, change, copy or delete a catalog entry", Agent: []string{"prepare_entry"}, MCP: []string{"create_catalog_entry", "update_catalog_entry", "clone_catalog_entry", "delete_catalog_entry"},
			Note: "without secret_env and files; a delete leaves the containers to prepare_remove"},
		{Action: "change an env set", Agent: []string{"prepare_env_settings"}, MCP: []string{"update_env_set"}, Note: "plain settings only"},
		{Action: "change the web addresses", Agent: []string{"prepare_routes"}, MCP: []string{"set_routes"}, Note: "hostname, path and port; the options stay as they are"},
		{Action: "change the health checks", Agent: []string{"prepare_health_checks"}, MCP: []string{"set_health_checks"}},
		{Action: "remove an entry's container", Agent: []string{"prepare_remove"}, MCP: []string{"remove_entry"}},
		{Action: "see the databases", Agent: []string{"list_databases"}, MCP: []string{"list_databases"}, Note: "without the names of the settings that hold their addresses"},
		{Action: "see a database's backups", Agent: []string{"list_database_backups"}, MCP: []string{"list_database_backups"}, Note: "those that are stored"},
		{Action: "see an organization's domains", Agent: []string{"list_org_domains"}, MCP: []string{"list_domains"}, Note: "without the DNS record"},
		{Action: "ask for a project, access and a domain", Agent: []string{"request_setup"}, MCP: []string{"propose_setup"}, Note: "a card that opens the page where the person approves, as the next six; without a host's rules and its edge"},
		{Action: "ask to set up a database's backups", Agent: []string{"request_database_setup"}, MCP: []string{"request_database_setup"}, Note: "without the login for reading only"},
		{Action: "ask to restore a backup", Agent: []string{"request_database_restore"}, MCP: []string{"request_restore"}, Note: "the page proposes the services to stop"},
		{Action: "ask to move a database", Agent: []string{"request_database_move"}, MCP: []string{"request_database_move"}, Note: "the page proposes the services to stop"},
		{Action: "ask to copy a volume", Agent: []string{"request_volume_copy"}, MCP: []string{"request_volume_copy"}},
		{Action: "ask to approve servers", Agent: []string{"request_host_approval"}, MCP: []string{"request_host_approval"}, Note: "codes that the person typed in the chat"},
		{Action: "ask to remove hosts", Agent: []string{"request_host_removal"}, MCP: []string{"request_removal"}},
		{Action: "back up a database now", Agent: []string{"prepare_backup"}, MCP: []string{"run_database_backup"}, Note: "a card the person confirms"},
		{Action: "take a request back", Agent: []string{"prepare_take_back"}, MCP: []string{"withdraw_request"}, Note: "only the open request of the chat, and the person confirms"},
		{Action: "see the open page", Agent: []string{"current_page"}, Gap: "only the console has a page open"},
		{Action: "open a page", Agent: []string{toolLinkPage}, Gap: "MCP results carry console_url"},
		{Action: "find the best way to do something", MCP: []string{"how_to"}, Gap: "the ways named are MCP tools; the assistant shows a button to the console page"},
		{Action: "see what is new", MCP: []string{"whats_new"}, Gap: "the newest releases are in the support agent's prompt"},
	}
	for gap, tools := range map[string]string{
		gapConfirm: `confirm`,
		gapSetup:   `add_domain verify_domain set_alert_settings set_log_limit create_org create_project upgrade_agent`,
		gapEnvSet:  `create_env_set delete_env_set`,
		gapRequest: `connect_registry get_registry_connect_request request_env_copy get_env_copy_request request_file get_file_request request_env_value get_env_value_request
			request_unlock get_unlock_request request_sql_access request_sql_change get_sql_request request_host_session request_host_command
			request_backup_storage`,
		gapAnswer:  `get_setup_request get_database_request get_volume_copy_request get_host_approval_request get_removal_request`,
		gapSession: `get_host_session run_host_command end_host_session get_host_command`,
		gapSecret:  `list_env_sets check_host image_access`,
		gapDeep: `get_alert_settings get_log_limit get_health_checks host_disk_usage host_snapshot list_processes
			probe_service query_metrics host_policy_snippet shared_network_snippet`,
		gapStorage: `run_sql run_restore_test`,
	} {
		for _, name := range strings.Fields(tools) {
			rows = append(rows, toolparity.Row{Action: name, MCP: []string{name}, Gap: gap})
		}
	}
	return rows
}()

// mcpToolName finds the tools where the MCP server registers them: package
// tools is internal to mcp/, so this test reads its source.
var mcpToolName = regexp.MustCompile(`(?:mcp\.Tool\{\s*Name:\s*|catalogWriteTool\(\s*|registerEntryAction\(server, api, )"([a-z_]+)"`)

func mcpToolNames(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../../../mcp/internal/tools/*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no MCP tools found", err)
	}
	names := []string{feedback.ToolSend}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range mcpToolName.FindAllStringSubmatch(string(raw), -1) {
			names = append(names, m[1])
		}
	}
	return names
}

func TestAssistantToolParity(t *testing.T) {
	for _, p := range toolparity.Check(assistantParity, assistantToolNames(), mcpToolNames(t)) {
		t.Error(p)
	}
	if s := assistantToolNames(); len(s) != len((&assistantTurn{mayPrepare: true}).tools()) {
		t.Error("the rules and the turn do not list the same tools")
	}
}

// DD g2mp: a release brought tools that the assistants' facts did not name, so
// they knew nothing of the feature.
func TestFactsNameEveryMCPTool(t *testing.T) {
	_, listed, _ := strings.Cut(support.Facts(), "\n## MCP tools\n")
	listed, _, _ = strings.Cut(listed, "\n## ")
	for _, name := range mcpToolNames(t) {
		if !strings.Contains(listed, "`"+name+"`") {
			t.Errorf("support/llms.txt, MCP tools: %s is missing. Add it, and what the feature does, also under Features", name)
		}
	}
}

// A page without a name in the console gets a button that does not say where it leads.
func TestAssistantPagesHaveNamesInTheConsole(t *testing.T) {
	raw, err := os.ReadFile("../../../console/src/lib/assistant-words.ts")
	if err != nil {
		t.Fatal(err)
	}
	_, words, _ := strings.Cut(string(raw), "const PAGES")
	for _, page := range assistantPageNames() {
		if !strings.Contains(words, "\n\t"+page+": '") {
			t.Errorf("console/src/lib/assistant-words.ts has no name for %s", page)
		}
	}
}
