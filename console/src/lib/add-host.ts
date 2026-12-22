import { t } from './i18n';

/**
 * Instructions an admin pastes into their own AI agent. The agent runs every step, enrols the host with
 * `--approve` and gives the person the `approve:` link it prints; only the person approves the host.
 * With `server` (already checked by `acceptedServerUrl`) the agent puts it in `--server`; the URL sits on its own
 * line so it cannot run into the sentence. Without it the agent gets the URL from Deploybot MCP `list_orgs`.
 * `slug` is interpolated as is: `parseProject` accepts only `^[a-z0-9-]+$`. Null (the org page) leaves the project
 * slug for the admin to fill in.
 */
export function agentPrompt(slug: string | null, server?: string | null): string {
	return [
		slug ? t('addhost_prompt_project', { slug }) : t('addhost_prompt_org'),
		t('addhost_prompt_follow', { url: 'https://deploybot.dev/llms.txt' }),
		t('addhost_prompt_stop', { slug: slug ?? '<project slug>' }),
		...(server ? [t('addhost_prompt_enrol_server'), server] : [t('addhost_prompt_enrol')]),
		t('addhost_prompt_never')
	].join('\n');
}

/** The agent accepts ws:// only for a loopback dev server, and only with --insecure-dev. */
export function loopbackWs(server: string | null): boolean {
	if (!server) return false;
	try {
		const url = new URL(server);
		return url.protocol === 'ws:' && !url.username && !url.password && (url.hostname === '127.0.0.1' || url.hostname === 'localhost' || url.hostname === '[::1]');
	} catch {
		return false;
	}
}

export const PLACEHOLDER_SERVER = '<your server URL>';

/**
 * The enrol command (api-v1 v1.70, bot-agent v0.2.22): the host prints a link to approve it. `server` was checked
 * by `acceptedServerUrl` (no quotes or shell characters), so it is safe inside the single quotes. Null shows a placeholder.
 */
export function enrolCommand(server: string | null): string {
	return `sudo ./install.sh enroll --server '${server ?? PLACEHOLDER_SERVER}' --runner${loopbackWs(server) ? ' --insecure-dev' : ''} --approve`;
}

/** Placeholders for the ssh form: the console knows neither the host nor where the bundle was unpacked. */
export const PLACEHOLDER_SSH_HOST = '<host>';
export const PLACEHOLDER_BUNDLE_DIR = '<bundle dir>';

/**
 * The enrol command run from another machine over `ssh -t` (so sudo can ask for a password).
 * `server` was checked by `acceptedServerUrl` (no `$`, backticks or quotes), so it is safe in single quotes
 * inside the double-quoted remote command.
 */
export function sshEnrolCommand(server: string | null): string {
	return `ssh -t ${PLACEHOLDER_SSH_HOST} "${enrolCommand(server).replace('./install.sh', `${PLACEHOLDER_BUNDLE_DIR}/install.sh`)}"`;
}
