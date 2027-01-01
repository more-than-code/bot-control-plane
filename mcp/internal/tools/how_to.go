package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// howTo is the best way to reach one goal: which tools, in which order, and
// what is left for the person. The person often does not know what Deploybot
// can do, and their agent then falls back on a browser, screen control or a
// list of steps to click (DD ombo). how_to_test.go checks that every tool
// named here exists and that every tool is in at least one path.
type howTo struct {
	Topic string `json:"topic"`
	// Goal is what the person wants, in their words.
	Goal string `json:"goal"`
	// Steps are the agent's calls in order.
	Steps []string `json:"steps"`
	// Person is all the person has to do.
	Person string `json:"person"`
	// Avoid names the harder ways agents have taken.
	Avoid string `json:"avoid,omitempty"`
}

// howToConfirmRule limits the rule to lead: the steps name confirm often, and
// it is the person's yes that comes before it.
const howToConfirmRule = "Call confirm only after the person has seen the plan and agreed to it. That holds for every confirm in the steps."

// howToRules hold for every goal.
var howToRules = []string{
	"Take the first way that fits and lead: do not ask the person to choose between ways, or to know which one exists.",
	"Do what a tool can do yourself. Leave the person only what a path names under person: usually to agree to a plan, or to open one link.",
	howToConfirmRule,
	"Propose names, versions and settings with a reason, and let the person correct them. Do not ask for a value you can read, work out or have generated.",
	"Never use a browser, screen control, SSH or a terminal for something a tool here does.",
	"Post a link as it is. Do not write out where to click.",
}

var howTos = []howTo{
	{
		Topic: "new_app",
		Goal:  "Put a new app or service online",
		Steps: []string{
			"Deploybot runs container images. If the code has none yet, write its Dockerfile and a build that pushes the image to a registry, such as GitHub Actions to ghcr.io.",
			"list_projects. If none fits, create_project in the person's own account or organization (list_orgs); create_org only when they want a separate organization.",
			"list_hosts with project_id. If no host fits, list_hosts with org_id; with none at all, follow add_host.",
			"image_access for the image. If it is private, follow private_image.",
			"For its settings, follow secret_value. Then create_catalog_entry, and confirm once the person agrees. To copy an app that is already there, clone_catalog_entry.",
			"check_readiness with the entry and the host. Put every missing setup step (host access, the allowed image, a domain name, the edge) into one propose_setup and post its link.",
			"deploy_entry, confirm, then entry_status and entry_logs to see that it works. For a public address, follow web_address.",
		},
		Person: "Agrees to the plans and opens one setup link.",
		Avoid:  "Running docker on the host over SSH, or sending the person through the console page by page.",
	},
	{
		Topic: "new_version",
		Goal:  "Deploy a new version of an app",
		Steps: []string{
			"list_catalog, then list_image_tags for the entry to find the tag. Propose the newest one that fits.",
			"set_entry_image, confirm, then deploy_entry for each host that runs it, and confirm.",
			"If its settings change too, use get_catalog_entry and update_catalog_entry instead of set_entry_image.",
			"When the version changes a database, run_database_backup first.",
		},
		Person: "Agrees to the plans.",
		Avoid:  "Pulling the image on the host by hand.",
	},
	{
		Topic: "app_problem",
		Goal:  "Find out why an app or a deploy fails, or go back to the version before",
		Steps: []string{
			"list_problems with project_id, then deploy_history for the entry and host: the reason and the end of the log.",
			"For an app that runs badly: entry_status, entry_logs, list_services, get_health_checks, service_health_history, and probe_service for a check now.",
			"Fix the cause, then deploy_entry again. If people are affected now, rollback_entry to a digest from deploy_history first.",
			"set_health_checks, or the health_policy of update_catalog_entry, lets Deploybot notice it, restart it or roll it back next time.",
		},
		Person: "Agrees to the plan.",
		Avoid:  "Asking the person to copy logs from a terminal or the console.",
	},
	{
		Topic: "start_stop",
		Goal:  "Start, stop or restart something",
		Steps: []string{
			"A program entry: run_entry, stop_entry or restart_entry, then confirm.",
			"An image entry: deploy_entry with force starts the stored version again, also to pick up changed settings; remove_entry takes it off one host and keeps its volumes and the entry.",
		},
		Person: "Agrees to the plan.",
	},
	{
		Topic: "secret_value",
		Goal:  "Give an app a secret, an API key or another setting",
		Steps: []string{
			"list_env_sets shows what is saved. Take the first case that fits.",
			"Another project of the organization has the value: request_env_copy, then get_env_copy_request.",
			"Deploybot can make it (a database password, a signing key, a webhook or session secret): generate in create_env_set or update_env_set, then confirm. A URL that holds it is a plain template with ${KEY}.",
			"Another company issues it (an API key, a client secret): request_env_value, then get_env_value_request. If you have a tool for that company, create or find the key's page there for the person first.",
			"It is not secret and you know it: update_env_set, or env of update_catalog_entry. Only the person knows it, such as a client ID: request_env_value with plain.",
			"Several belong together, such as an access key ID and its secret, or a client ID and its client secret: one request_env_value with values, so the person gets one link and saves them at once.",
			"Deploy each entry in used_by again: a running app keeps the old value until then.",
		},
		Person: "Agrees to the plan, or opens a link and pastes the value there.",
		Avoid:  "Having a secret typed in the chat or a file, asking the person to invent a password, or giving them an openssl command.",
	},
	{
		Topic: "password_elsewhere",
		Goal:  "Get a strong password or key to paste into another service",
		Steps: []string{
			"Make it in Deploybot: create_env_set, or update_env_set for a set that exists, with a key that has generate (kind password unless the other service wants hex or base64url), then confirm. Pick the project and a clear name yourself.",
			"list_env_sets, then post the key's console_url: it opens the key's row, where the person presses Reveal once. To see it again later: reveal_url and Show value. They copy it and paste it into the other service.",
			"An app of theirs uses the same key by name, so nobody types it twice. If nothing here needs it later, offer delete_env_set.",
		},
		Person: "Opens the link, copies the password and pastes it where it is needed.",
		Avoid:  "Asking the person to think of one, writing one in the chat, or giving them a terminal command.",
	},
	{
		Topic: "private_image",
		Goal:  "Pull an image from a private registry",
		Steps: []string{
			"image_access says whether the stored login works and why not.",
			"ghcr.io: connect_registry, post its link, then get_registry_connect_request. When refusal is org_restricted, post github_url instead.",
			"Another registry: post the console_url that image_access returned.",
		},
		Person: "Approves on github.com, or adds the login on the page you linked.",
		Avoid:  "Asking for a registry token in the chat, or docker login on the host.",
	},
	{
		Topic: "app_file",
		Goal:  "Give an app a config file, certificate or key file",
		Steps: []string{
			"request_file, post its link, then get_file_request.",
			"Name the file in files of create_catalog_entry or update_catalog_entry, then deploy_entry.",
			"A file that is already there is replaced in the console: get_catalog_entry has the entry's console_url.",
		},
		Person: "Opens the link and pastes or picks the file.",
		Avoid:  "Copying the file to the host with scp, or pasting its content in the chat.",
	},
	{
		Topic: "web_address",
		Goal:  "Give an app a domain name with HTTPS",
		Steps: []string{
			"list_routes and list_domains. A name under a verified domain needs no new domain.",
			"A new domain: add_domain, then make the TXT record it returns at the DNS provider, with a DNS tool if you have one, then verify_domain.",
			"One propose_setup for the name (domain_id, domain_pattern) and the host's edge (edge_on). Point the name's DNS record at the host.",
			"set_routes, then confirm. Certificates are automatic.",
		},
		Person: "Opens the setup link and agrees to the plan. Adds the DNS records only when you have no tool for their DNS provider.",
		Avoid:  "Installing nginx, Caddy or certbot on the host.",
	},
	{
		Topic: "add_host",
		Goal:  "Add a server to Deploybot",
		Steps: []string{
			"Follow https://github.com/more-than-code/bot-agent/blob/main/docs/enrol-agent.md with enrol_server_url from list_orgs. Give one command at a time, with every value filled in.",
			"One machine: the person opens the approve: link its enrol command prints. Several, or for projects you know: request_host_approval with their codes and every project in projects, then get_host_approval_request.",
			"propose_setup lets projects deploy to it later, also to several hosts in one link; then get_setup_request.",
		},
		Person: "Runs the commands on the server and opens the approval link. A new server is the one case where they need a terminal.",
		Avoid:  "Asking for their SSH key or password.",
	},
	{
		Topic: "host_setup",
		Goal:  "Allow a project, an image, the edge or an update on a server",
		Steps: []string{
			"check_readiness names what is missing. Put it all into one propose_setup, then get_setup_request.",
			"Only for a step that comes back needs_root: show its snippet. host_policy_snippet and shared_network_snippet give the lines for what only root can open, such as a shared network or private ports.",
			"A newer agent: upgrade_agent, then confirm.",
			"When to warn about memory, disk or CPU: get_alert_settings, then set_alert_settings and post its link.",
		},
		Person: "Opens one link. Adds lines as root only when the result says needs_root.",
		Avoid:  "Starting with runner.toml or SSH before propose_setup.",
	},
	{
		Topic: "host_problem",
		Goal:  "Find out why a server is slow, full or offline, or what runs on it",
		Steps: []string{
			"list_problems with org_id, then host_snapshot for now and query_metrics for the past.",
			"A full disk: host_disk_usage. What runs there that Deploybot did not start: check_host and list_processes.",
			"Only when no tool can do it, such as an agent that does not start, and list_hosts shows ssh_access ready: request_host_session, get_host_session, run_host_command, and end_host_session when done.",
			"ssh_access is none for every host: the organization has no SSH relay. Its owner can set one up once with a guide in the console, where the server allows it: post <console>/orgs/<org_id>/relay, with the console's address from a link of list_hosts. The page is not found where it is not allowed; then say so and do not ask again.",
			"The same on the server that runs Deploybot itself: request_host_command for one command, then get_host_command once the person has sent its output.",
		},
		Person: "Nothing for the checks. Approves a session, or one command, with their passkey when one is needed.",
		Avoid:  "Asking the person to run top, df or journalctl.",
	},
	{
		Topic: "database_safety",
		Goal:  "Back up, restore or move a Postgres database",
		Steps: []string{
			"list_databases. If it is not there: its URL must be in an env set, as a secret or as a plain template with ${KEY} (follow secret_value); then request_database_setup and get_database_request. Once it is saved, the person changes that URL and its ${KEY} parts in the console.",
			"The organization has no backup storage yet: request_backup_storage with its S3 bucket.",
			"A backup now, such as before a migration: run_database_backup. Proof that a backup works: run_restore_test.",
			"Go back: list_database_backups, then request_restore; say how old the backup is.",
			"To another host or a newer Postgres: request_database_move with mode rehearsal, then final.",
		},
		Person: "Opens the link and approves. For the storage: makes the bucket and its key, and enters the key behind the link.",
		Avoid:  "Dumping or loading the database by hand on the host.",
	},
	{
		Topic: "move_app",
		Goal:  "Move an app with its files to another server",
		Steps: []string{
			"check_readiness for the new host. Put what is missing into one propose_setup, then get_setup_request. Do not deploy the app there yet: its volume must be empty.",
			"request_volume_copy for each volume, for a large one with mode rehearsal first, then final; follow it with get_volume_copy_request.",
			"deploy_entry on the new host, set_routes to point the hostname there, then entry_status. A Postgres database moves with request_database_move.",
		},
		Person: "Opens one link for each copy and approves it with their passkey.",
		Avoid:  "Copying files with scp, rsync or a bucket, or asking for an SSH key.",
	},
	{
		Topic: "database_data",
		Goal:  "Look at or change data in a database",
		Steps: []string{
			"request_sql_access once for the whole piece of work, get_sql_request, then run_sql.",
			"A change: read with run_sql what it will touch, then request_sql_change. Tables that come from migrations change with a migration.",
		},
		Person: "Opens the link, checks that the code matches and allows it with their passkey.",
		Avoid:  "Asking for the database password, or for the person to run queries.",
	},
	{
		Topic: "old_logs",
		Goal:  "Delete a project's logs after a number of days",
		Steps: []string{
			"get_log_limit for the present limit and what it covers.",
			"set_log_limit with the days, for several projects in one call (project_ids), then post its one link. Say what its description says about the pause.",
			"get_log_limit again a day later: it says for each server whether the limit holds.",
		},
		Person: "Opens the link and saves.",
		Avoid:  "logrotate, a cron job, or deleting log files on the host.",
	},
	{
		Topic: "protected_project",
		Goal:  "Change a project that answers project_protected",
		Steps: []string{
			"request_unlock once for all the work, post its link and code together, then get_unlock_request.",
			"Repeat the refused call.",
		},
		Person: "Opens the link, checks that the code matches and approves with their passkey.",
		Avoid:  "Looking for a way around it.",
	},
	{
		Topic: "take_back_link",
		Goal:  "Take back a link you gave that was a mistake or is no longer needed",
		Steps: []string{
			"withdraw_request with the link's request_id, which is also the last part of the link. It works at once, for every link that came with a request_id.",
			"What the person already approved stays as it is: the answer names the tool that reads it.",
		},
		Person: "Nothing.",
		Avoid:  "Telling the person to ignore the link, to decline it or to wait until it expires.",
	},
	{
		Topic: "remove",
		Goal:  "Remove an app or a server",
		Steps: []string{
			"An app from one host: remove_entry. The app altogether: delete_catalog_entry with remove_containers. Its settings: delete_env_set. Then confirm each.",
			"Servers that are gone for good: one request_removal for all of them, then get_removal_request.",
		},
		Person: "Agrees to the plan, or opens one link.",
		Avoid:  "Asking the person to remove them one by one in the console.",
	},
	{
		Topic: "something_else",
		Goal:  "Something no other topic covers",
		Steps: []string{
			"Search this server's tools for it by name first. whats_new shows what was added lately; a tool that is missing appears once the person reconnects Deploybot.",
			"If only the console can do it, post the console_url of the nearest result, such as list_hosts, get_catalog_entry or list_domains.",
			"If Deploybot cannot do it at all, say so plainly, then use another tool. When the person wants to suggest it to the makers, send_report.",
		},
		Person: "Opens the link, if there is one.",
		Avoid:  "Taking over the person's screen or browser to click through the console.",
	},
}

// howToHint is best_way in the results agents read first (list_projects,
// list_orgs): some AI apps never show their model the server instructions,
// and some read only the JSON of a result.
const howToHint = "Before you give the person a manual step, or use a browser, screen control, SSH or a terminal, call how_to: it names the tools that do it."

func howToTopics() []string {
	names := make([]string, len(howTos))
	for i, h := range howTos {
		names[i] = h.Topic
	}
	return names
}

func howToSchema() json.RawMessage {
	raw, err := json.Marshal(map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"topic": map[string]any{
				"type":        "string",
				"enum":        howToTopics(),
				"description": "The goal to get the steps for. Leave it out to list every topic with its goal.",
			},
		},
	})
	if err != nil {
		panic(err) // strings only: it cannot fail
	}
	return raw
}

// registerHowTo adds how_to. No API call: the paths are in this build.
func registerHowTo(server *mcp.Server) {
	addTool(server, &mcp.Tool{
		Name:  "how_to",
		Title: "Find the best way to do it",
		Description: "Call this first when the person says what they want and the best way is not obvious, and always before you give them a step to do by hand, send them to the console, or use a browser, computer use (screen control), SSH or a terminal. " +
			"Deploybot's tools do most of it, and the person may not know that. Returns, for one topic, the recommended way: goal, steps (which tools, in order), person (all that is left for them) and avoid (harder ways not to take). " +
			"Topics cover: deploy an app or a new version, a failed deploy, logs, rollback, restart; an API key, secret or environment variable; a strong password to paste into another service; a private image or registry login; a config file; a domain name and HTTPS; add, set up, check or remove a server; back up, restore, move, read or change a database; a protected project; take back a link. " +
			"Without topic it lists every topic with its goal. Changes nothing. Does not contact any host or call the API.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: howToSchema(),
	}, func(_ context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			Topic string `json:"topic"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		return howToResult(in.Topic)
	})
}

func howToResult(topic string) *mcp.CallToolResult {
	if topic == "" {
		return howToList()
	}
	for _, h := range howTos {
		if h.Topic != topic {
			continue
		}
		payload, err := json.Marshal(struct {
			howTo
			Rules []string `json:"rules"`
		}{h, howToRules})
		if err != nil {
			return toolError("error", "internal error")
		}
		return present(payload, "The best way to: "+h.Goal)
	}
	return badRequest(errors.New("topic must be one of " + strings.Join(howToTopics(), ", ")))
}

func howToList() *mcp.CallToolResult {
	type item struct {
		Topic string `json:"topic"`
		Goal  string `json:"goal"`
	}
	items := make([]item, len(howTos))
	for i, h := range howTos {
		items[i] = item{h.Topic, h.Goal}
	}
	payload, err := json.Marshal(struct {
		Topics []item   `json:"topics"`
		Rules  []string `json:"rules"`
	}{items, howToRules})
	if err != nil {
		return toolError("error", "internal error")
	}
	return present(payload, fmt.Sprintf("%d topics. Call how_to again with the topic that fits.", len(items)))
}

// withHowTo adds best_way to a JSON object. Anything else is returned as it is.
func withHowTo(payload json.RawMessage) json.RawMessage {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(payload, &body); err != nil || body == nil {
		return payload
	}
	hint, err := json.Marshal(howToHint)
	if err != nil {
		return payload
	}
	body["best_way"] = hint
	out, err := json.Marshal(body)
	if err != nil {
		return payload
	}
	return out
}
