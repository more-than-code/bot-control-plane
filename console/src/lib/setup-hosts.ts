import { sentences } from './approval-effects';
import { outcomeText } from './deploy-log';
import { t } from './i18n';
import { edgeWaitsForRoot, isRetry, needsRoot, tickedAtLoad, waitsForHost, type SetupRequest, type SetupStep, type SeveralHost } from './setup-request';

/**
 * The hosts of a setup request for several (api-v1 v1.105, docs/spec-setup-several-hosts.md): what the page says about
 * each one, and which of them start unticked. All of it comes from the API's page data; the agent writes none of it.
 */

/** The projects on a host that this request is not about. */
function otherProjects(host: SeveralHost, request: SetupRequest): number {
	return host.projects.filter((used) => !request.projects.some((project) => project.project_id === used.project_id)).length;
}

/**
 * Why a host is not like the others, or null. It then starts unticked: an agent that was misled could hide a host that
 * matters among test hosts. A host that runs a protected project always counts; one that other projects use counts when at
 * least two hosts here are used by none.
 */
export function unlikeOthers(host: SeveralHost, request: SetupRequest): string | null {
	if (host.guarded != null) return t('setup_host_guarded', { project: host.guarded });
	const count = otherProjects(host, request);
	const empty = request.hosts.filter((other) => other.status !== 'removed' && otherProjects(other, request) === 0).length;
	return count > 0 && empty >= 2 ? t('setup_host_used', { count }) : null;
}

/**
 * Ticked when the page loads. With several hosts: not on a host unlike the others, also the lines for a host's root, a
 * change that waits for an offline host, an edge that waits for the root, and
 * everything an earlier Approve left, since the person ticked it then.
 */
export function startsTicked(step: SetupStep, request: SetupRequest): boolean {
	if (request.hosts.length === 0) return tickedAtLoad(step) || edgeWaitsForRoot(step, request);
	const host = request.hosts.find((item) => item.id === step.host);
	if (isRetry(request)) return host?.status !== 'removed' && (step.state === 'proposed' || step.state === 'failed');
	return (tickedAtLoad(step) || needsRoot(step) || waitsForHost(step, request) || edgeWaitsForRoot(step, request)) && (!host || unlikeOthers(host, request) == null);
}

/** What the host is now: a new name, its status, and who uses it. */
export function hostFacts(host: SeveralHost): string[] {
	const status = host.status === 'removed' ? t('setup_host_removed') : t('setup_host_status', { status: outcomeText(host.status) });
	const facts = host.name === host.asked_name ? [status] : [t('setup_host_renamed', { name: host.asked_name }), status];
	if (host.status === 'removed') return facts;
	if (host.projects.length === 0) return [...facts, t('setup_host_unused')];
	const projects = host.projects.map((used) => {
		const key = used.level === 'deploy' ? (used.protected ? 'setup_use_deploy_protected' : 'setup_use_deploy') : used.protected ? 'setup_use_metrics_protected' : 'setup_use_metrics';
		return t(key, { project: used.name });
	});
	return [...facts, t('setup_host_uses', { projects: projects.join(t('common_list_separator')) })];
}

/** Why these steps ask for the passkey: "Host “arm-prod” runs the protected project “Deploybot”." Null when no host does. */
export function passkeyCause(steps: SetupStep[], request: SetupRequest): string | null {
	const guarded = request.hosts.filter((host) => host.guarded != null && steps.some((step) => step.host === host.id));
	if (guarded.length === 0) return null;
	return sentences(guarded.map((host) => t('setup_passkey_cause', { host: host.name, project: host.guarded ?? '' })));
}
