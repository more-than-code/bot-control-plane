/** The support agent's words around the kit's chat: the questions to start with, what it is looking up, its page buttons and its limits. */
import type { ChatProblem } from '@more-than-code/product-kit-web/chat';
import type { HelpTopic } from './assistant.svelte';
import type { PageLink } from './assistant-chats';
import { t, type TextKey } from './i18n';
import { SITE_URL } from './site-url';

/** The API's own limit for one message. */
export const ASSISTANT_MAX_LENGTH = 2000;

/** What an answer may link to. A page of this console is only a button that the API built (D14). */
export const ASSISTANT_LINKS = [SITE_URL];

const STARTERS: Record<HelpTopic | 'any', TextKey[]> = {
	any: ['assist_ask_offline', 'assist_ask_failed', 'assist_ask_agent'],
	project: ['assist_ask_project', 'assist_ask_start', 'assist_ask_agent'],
	host: ['assist_ask_connect', 'assist_ask_offline', 'assist_ask_needs'],
	deploy: ['assist_ask_first', 'assist_ask_failed', 'assist_ask_ready']
};

/** Someone without a project has no host or deploy to ask about yet. */
export function starters(topic?: HelpTopic, hasProjects = true): string[] {
	return STARTERS[topic ?? (hasProjects ? 'any' : 'project')].map((key) => t(key));
}

const TOOLS: Record<string, TextKey> = {
	list_projects: 'assist_tool_projects',
	current_page: 'assist_tool_page',
	list_hosts: 'assist_tool_hosts',
	list_services: 'assist_tool_services',
	deploy_history: 'assist_tool_deploys',
	list_problems: 'assist_tool_problems',
	check_readiness: 'assist_tool_readiness',
	get_entry: 'assist_tool_entry',
	entry_status: 'assist_tool_entry',
	entry_logs: 'assist_tool_logs',
	deploy_detail: 'assist_tool_deploys',
	health_history: 'assist_tool_health',
	list_image_versions: 'assist_tool_versions',
	list_routes: 'assist_tool_routes',
	list_my_reports: 'assist_tool_my_reports',
	propose_report: 'assist_tool_report',
	prepare_deploy: 'assist_tool_prepare',
	prepare_rollback: 'assist_tool_prepare',
	prepare_restart: 'assist_tool_prepare',
	prepare_stop: 'assist_tool_prepare',
	prepare_run: 'assist_tool_prepare',
	prepare_image_version: 'assist_tool_prepare',
	prepare_entry: 'assist_tool_prepare',
	prepare_env_settings: 'assist_tool_prepare',
	prepare_routes: 'assist_tool_prepare',
	prepare_health_checks: 'assist_tool_prepare',
	prepare_remove: 'assist_tool_prepare',
	prepare_backup: 'assist_tool_prepare',
	prepare_take_back: 'assist_tool_prepare',
	list_databases: 'assist_tool_databases',
	list_database_backups: 'assist_tool_backups',
	list_org_domains: 'assist_tool_domains',
	request_setup: 'assist_tool_request',
	request_database_setup: 'assist_tool_request',
	request_database_restore: 'assist_tool_request',
	request_database_move: 'assist_tool_request',
	request_volume_copy: 'assist_tool_request',
	request_host_approval: 'assist_tool_request',
	request_host_removal: 'assist_tool_request'
};

export function toolText(tool: string): string | undefined {
	return Object.hasOwn(TOOLS, tool) ? t(TOOLS[tool]) : undefined;
}

/** The console's word for each page the agent may point to (`assistantPages` in the API). */
const PAGES: Record<string, TextKey> = {
	projects: 'shell_projects',
	project_hosts: 'host_list',
	project_catalog: 'catalog_title',
	project_databases: 'db_title',
	project_members: 'perm_members',
	project_settings: 'project_settings',
	host_overview: 'hpage_overview',
	host_processes: 'hpage_processes',
	host_services: 'catalog_services',
	host_check: 'hcheck_tab',
	host_files: 'hpage_files',
	host_policy: 'hpage_policy',
	host_ssh: 'ssh_tab',
	organization_projects: 'shell_projects',
	organization_hosts: 'host_list',
	organization_members: 'perm_members',
	organization_settings: 'project_settings',
	help_and_feedback: 'help_title',
	my_reports: 'help_mine',
	connected_apps: 'shell_connected_apps',
	passkeys: 'shell_passkeys',
	profile: 'shell_profile',
	sign_in_methods: 'shell_sign_in_methods',
	whats_new: 'shell_whats_new'
};

/** "Open Hosts · web-1". A page this console does not know yet still opens. */
export function pageLinkText({ page, name }: PageLink): string {
	const title = Object.hasOwn(PAGES, page) ? t(PAGES[page]) : '';
	if (!title) return t('assist_open_page');
	return t('assist_open', { page: name ? `${title} · ${name}` : title });
}

/** Three limits in the person's words; the kit's sentence for everything else. */
export function problemSentence(problem: ChatProblem): string | undefined {
	if (problem.code === 'chat_limit') return t('assist_limit');
	if (problem.code === 'chat_resting') return t('assist_resting');
	if (problem.code === 'chat_full') return t('assist_full');
	return undefined;
}
