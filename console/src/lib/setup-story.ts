import type { Story } from '@more-than-code/product-kit-web/approval';
import { askedText, claimBy } from './asked-by';
import { formatAgo } from './format';
import { t } from './i18n';
import { hostRefuses, placesOf, policyAt, projectsWith, type SetupAfter } from './setup-after';
import { actingSteps, isOpenStep, needsRoot, rootSteps, stepGroups, type SetupRequest, type SetupStep } from './setup-request';

/**
 * "The whole story" on the setup page (docs/spec-approval-effects.md, A2): who asked, the approval, what it makes
 * possible, and the agent's note. The first three repeat, in a few words, what the page states below; only the note is
 * the agent's.
 */

/** Where the request stands. */
export type SetupStatus = 'pending' | 'approved' | 'declined' | 'expired';

const COUNTS = {
	create_project: 'appr_story_project',
	host_access: 'appr_story_permission',
	domain: 'appr_story_name',
	host_policy: 'appr_story_change',
	host_edge: 'appr_story_change'
} as const satisfies Record<SetupStep['step'], string>;

/** "1 permission", "12 permissions, 12 domain names", or "4 changes" when they are of more kinds or change a host. */
function counted(steps: SetupStep[], root: boolean): string {
	if (steps.length === 0) return t(root ? 'appr_story_root' : 'appr_story_nothing');
	const kinds = stepGroups(steps);
	if (kinds.length > 2 || (kinds.length === 2 && steps.some((step) => step.step === 'host_policy' || step.step === 'host_edge'))) return t('appr_story_change', { count: steps.length });
	return kinds.map((kind) => t(COUNTS[kind.step], { count: kind.steps.length })).join(t('common_list_separator'));
}

/** What the project can do once these steps have run; null when they only change records. `over`: they never will, and the strip says so. */
function possible(steps: SetupStep[], request: SetupRequest, after: SetupAfter | undefined, over: boolean): string | null {
	const deploying = projectsWith('deploy', steps, request);
	const places = placesOf(steps, request);
	if (places.length > 1) return possibleOnHosts(steps, request, after, over);
	if (deploying.length > 0) {
		const count = deploying.length;
		if (over) return t('appr_story_deploy', { count });
		// Without the host's policy it is not known whether the host will let them.
		if (!after || !policyAt(places[0], after)) return t('appr_story_given', { count });
		return t(hostRefuses(deploying, steps, after, request).length > 0 ? 'appr_story_blocked' : 'appr_story_deploy', { count });
	}
	const seeing = projectsWith('metrics', steps, request);
	if (seeing.length > 0) return t('appr_story_see', { count: seeing.length });
	return serves(steps);
}

/** The same for steps on several hosts, which it counts. */
function possibleOnHosts(steps: SetupStep[], request: SetupRequest, after: SetupAfter | undefined, over: boolean): string | null {
	const deploying = projectsWith('deploy', steps, request);
	const n = placesOf(steps, request).length;
	const count = deploying.length;
	if (count > 0) {
		if (over) return t('appr_story_hosts_deploy', { count, n });
		if (!after || placesOf(steps, request).some((place) => !policyAt(place, after))) return t('appr_story_hosts_given', { count, n });
		return t(hostRefuses(deploying, steps, after, request).length > 0 ? 'appr_story_hosts_blocked' : 'appr_story_hosts_deploy', { count, n });
	}
	const seeing = projectsWith('metrics', steps, request);
	return seeing.length > 0 ? t('appr_story_hosts_see', { count: seeing.length, n }) : serves(steps);
}

function serves(steps: SetupStep[]): string | null {
	const served = new Set(steps.filter((step) => step.step === 'domain').map((step) => step.project));
	return served.size > 0 ? t('appr_story_serve', { count: served.size }) : null;
}

export function setupStory(request: SetupRequest, ticked: Record<string, boolean>, status: SetupStatus, after: SetupAfter | undefined, now: number = Date.now()): Story {
	const ran = request.steps.filter((step) => step.state === 'done');
	const steps = status === 'pending' ? actingSteps(request, ticked) : status === 'approved' ? ran : request.steps.filter((step) => isOpenStep(step) && !needsRoot(step));
	const act = counted(steps, (status === 'pending' ? rootSteps(request, ticked) : request.steps.filter(needsRoot)).length > 0);
	return {
		asked: request.created_at ? askedText(request, 'appr_story_asked', { ago: formatAgo(request.created_at, now) }) : askedText(request, 'appr_story_asked_ever'),
		act: status === 'pending' ? act : status === 'approved' && ran.length > 0 ? t('appr_story_approved', { act }) : t('appr_story_unchanged'),
		// The edge gives no project an access: it is said only when nothing else is.
		next: possible(steps.filter((step) => step.step !== 'host_edge'), request, after, status === 'declined' || status === 'expired') ?? (steps.some((step) => step.step === 'host_edge') ? t('appr_story_edge') : null),
		by: claimBy(request),
		claim: request.reason.trim() || null,
		claimHint: t('appr_story_claim_hint')
	};
}
