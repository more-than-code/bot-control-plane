import type { Story } from '@more-than-code/product-kit-web/approval';
import { formatAgo } from './format';
import { t } from './i18n';
import { hostRefuses, projectsWith, type SetupAfter } from './setup-after';
import { actingSteps, isOpenStep, needsRoot, stepGroups, type SetupRequest, type SetupStep } from './setup-request';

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
	host_policy: 'appr_story_change'
} as const satisfies Record<SetupStep['step'], string>;

/** "1 permission", "12 permissions, 12 domain names", or "4 changes" when they are of more kinds or change a host. */
function counted(steps: SetupStep[], request: SetupRequest): string {
	if (steps.length === 0) return t(request.steps.some(needsRoot) ? 'appr_story_root' : 'appr_story_nothing');
	const kinds = stepGroups(steps);
	if (kinds.length > 2 || (kinds.length === 2 && steps.some((step) => step.step === 'host_policy'))) return t('appr_story_change', { count: steps.length });
	return kinds.map((kind) => t(COUNTS[kind.step], { count: kind.steps.length })).join(t('common_list_separator'));
}

/** What the project can do once these steps have run; null when they only change records. `over`: they never will, and the strip says so. */
function possible(steps: SetupStep[], request: SetupRequest, after: SetupAfter | undefined, over: boolean): string | null {
	const deploying = projectsWith('deploy', steps, request);
	if (deploying.length > 0) {
		const count = deploying.length;
		if (over) return t('appr_story_deploy', { count });
		// Without the host's policy it is not known whether the host will let them.
		if (!after?.policy) return t('appr_story_given', { count });
		return t(hostRefuses(deploying, steps, after).length > 0 ? 'appr_story_blocked' : 'appr_story_deploy', { count });
	}
	const seeing = projectsWith('metrics', steps, request);
	if (seeing.length > 0) return t('appr_story_see', { count: seeing.length });
	const served = new Set(steps.filter((step) => step.step === 'domain').map((step) => step.project));
	return served.size > 0 ? t('appr_story_serve', { count: served.size }) : null;
}

export function setupStory(request: SetupRequest, ticked: Record<string, boolean>, status: SetupStatus, after: SetupAfter | undefined, now: number = Date.now()): Story {
	const ran = request.steps.filter((step) => step.state === 'done');
	const steps = status === 'pending' ? actingSteps(request, ticked) : status === 'approved' ? ran : request.steps.filter((step) => isOpenStep(step) && !needsRoot(step));
	const act = counted(steps, request);
	return {
		asked: request.created_at ? t('appr_story_asked', { ago: formatAgo(request.created_at, now) }) : t('appr_story_asked_ever'),
		act: status === 'pending' ? act : status === 'approved' && ran.length > 0 ? t('appr_story_approved', { act }) : t('appr_story_unchanged'),
		next: possible(steps, request, after, status === 'declined' || status === 'expired'),
		claim: request.reason.trim() || null,
		claimHint: t('appr_story_claim_hint')
	};
}
