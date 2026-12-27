import type { ApprovalEffect, ApprovalImpact, ApprovalSeverity, ApprovalTouch } from '@more-than-code/product-kit-web/approval';
import { i18n, t, type TextKey } from './i18n';
import { actingSteps, domainFacts, hostsOfSteps, nowLevel, projectsOfSteps, projectsToBe, rootSteps, stepHost, stepProject, waitsForHost, type SetupPolicy, type SetupRequest, type SetupStep } from './setup-request';

/**
 * What an approval changes, writes and starts (docs/spec-approval-effects.md): the level, what it touches and the four
 * rows of an approve page. The level and the touches come from the fixed table below over the stored steps. Whoever
 * asked has no say in them, and a kind without a row here does not compile.
 */

/** Deploybot's strip: these five, on every approve page. */
export type Touch = Extract<ApprovalTouch, 'access' | 'host_files' | 'programs' | 'secrets' | 'data'>;
export type Impact = ApprovalImpact & { touches: Record<Touch, boolean> };

type ActKind = 'create_project' | 'metrics_access' | 'deploy_access' | 'domain' | 'host_policy';
type Act = { severity: ApprovalSeverity; touches: Touch[]; kind: TextKey; why: TextKey };

const ACTS: Record<ActKind, Act> = {
	create_project: { severity: 'low', touches: ['access'], kind: 'appr_kind_project', why: 'appr_why_create' },
	metrics_access: { severity: 'low', touches: ['access'], kind: 'appr_kind_permission', why: 'appr_why_metrics' },
	deploy_access: { severity: 'medium', touches: ['access'], kind: 'appr_kind_permission', why: 'appr_why_deploy' },
	domain: { severity: 'medium', touches: ['access'], kind: 'appr_kind_domain', why: 'appr_why_domain' },
	host_policy: { severity: 'medium', touches: ['access', 'host_files'], kind: 'appr_kind_policy', why: 'appr_why_policy' }
};

const SEVERITIES: ApprovalSeverity[] = ['low', 'medium', 'high'];

/** The highest level of some acts, and everything any of them touches. */
function together(acts: Act[]): Pick<Impact, 'severity' | 'touches'> {
	const touched = (touch: Touch) => acts.some((act) => act.touches.includes(touch));
	return {
		severity: SEVERITIES[Math.max(...acts.map((act) => SEVERITIES.indexOf(act.severity)))],
		touches: { access: touched('access'), host_files: touched('host_files'), programs: touched('programs'), secrets: touched('secrets'), data: touched('data') }
	};
}

function actOf(step: SetupStep): ActKind {
	if (step.step !== 'host_access') return step.step;
	return step.level === 'metrics' ? 'metrics_access' : 'deploy_access';
}

/** The kinds that explain the level best, first. */
const SETUP_WHY: ActKind[] = ['deploy_access', 'host_policy', 'domain', 'metrics_access', 'create_project'];

/**
 * The level and the strip of a setup request, from its ticked steps; null when nothing would be approved. Lines the
 * host's root has to add count too, so the page never shows less than the request asks for.
 */
export function setupImpact(request: SetupRequest, ticked: Record<string, boolean>): Impact | null {
	const acting = actingSteps(request, ticked);
	const root = rootSteps(request, ticked);
	if (acting.length + root.length === 0) return null;
	const kinds = [...acting, ...root].map(actOf);
	const main = SETUP_WHY.find((kind) => kinds.includes(kind)) ?? kinds[0];
	const writes = acting.some((step) => step.step === 'host_policy');
	const deploying = projectsOfSteps(acting.filter((step) => actOf(step) === 'deploy_access'), request).length;
	const why = main === 'deploy_access' && writes ? 'appr_why_deploy_policy' : main === 'host_policy' && !writes ? 'appr_why_root' : ACTS[main].why;
	return {
		...together(kinds.map((kind) => ACTS[kind])),
		// The count is the title's: the lines for the root are not something Approve does.
		kind: acting.length > 1 ? t('appr_kind_setup', { n: acting.length }) : t(ACTS[actOf(acting[0] ?? root[0])].kind),
		reason: hostsReason(main, acting, root, request, deploying) ?? (main === 'deploy_access' && deploying > 1 ? t(writes ? 'appr_why_deploy_policy_many' : 'appr_why_deploy_many', { n: deploying }) : t(why))
	};
}

/** The reason when it is about more than one machine, or null. */
function hostsReason(main: ActKind, acting: SetupStep[], root: SetupStep[], request: SetupRequest, projects: number): string | null {
	const files = acting.filter((step) => step.step === 'host_policy').length;
	const n = hostsOfSteps(acting, request).length;
	const many = projects > 1;
	switch (main) {
		case 'deploy_access':
			if (n < 2) return null;
			if (files > 0) return t(many ? 'appr_why_hosts_deploy_policy_many' : 'appr_why_hosts_deploy_policy', { count: files, projects });
			return t(many ? 'appr_why_hosts_deploy_many' : 'appr_why_hosts_deploy', { n, projects });
		case 'host_policy':
			if (files === 0) return root.length > 1 ? t('appr_why_hosts_root') : null;
			return files > 1 ? t('appr_why_hosts_policy', { n: files }) : null;
		case 'metrics_access':
			return n > 1 ? t('appr_why_hosts_metrics', { n }) : null;
		default:
			return null;
	}
}

/** Sentences in a row, as the language joins them. */
export function sentences(parts: string[]): string {
	return parts.join(i18n.locale === 'en' ? ' ' : '');
}

/** What a policy step adds, less the projects that will not exist. */
export function policyAdds(step: SetupStep, request: SetupRequest, ticked: Record<string, boolean>): SetupPolicy {
	const adds = step.adds ?? step;
	const there = projectsToBe(request, ticked).map((project) => project.slug);
	return { edge: adds.edge, images: adds.images, projects: adds.projects.filter((slug) => there.includes(slug)) };
}

/** The most additions a row spells out; the list below the rows has them all. */
const SPELLED_OUT = 4;

/** The rows' facts about Deploybot's own records: a count of each kind, and for one step what it is. */
function changesRow(steps: SetupStep[], request: SetupRequest): ApprovalEffect {
	const row = { key: 'changes', label: t('appr_row_changes') };
	if (steps.length === 0) return { ...row, headline: null, detail: t('appr_no_records') };
	const count = (name: SetupStep['step']) => steps.filter((step) => step.step === name).length;
	const parts = ([['create_project', 'appr_project'], ['host_access', 'appr_permission'], ['domain', 'appr_name']] as const)
		.filter(([name]) => count(name) > 0)
		.map(([name, key]) => t(key, { count: count(name) }));
	// Inside a list an English part starts small: "One new project, one permission".
	const headline = parts.map((part, index) => (index === 0 ? part : part.charAt(0).toLowerCase() + part.slice(1))).join(t('common_list_separator'));
	const seen = steps.some((step) => step.step === 'host_access' && step.level === 'metrics') ? [t('appr_metrics_detail')] : [];
	const detail = steps.length === 1 ? oneChange(steps[0], request) : [t('appr_listed')];
	return { ...row, headline, detail: sentences([...detail, ...seen]), mark: steps.length };
}

function oneChange(step: SetupStep, request: SetupRequest): string[] {
	const project = stepProject(step, request)?.name ?? '';
	switch (step.step) {
		case 'create_project':
			return [t('appr_create_detail', { org: request.org_name })];
		case 'host_access':
			return [t(step.level === 'metrics' ? 'appr_metrics_gets' : 'appr_deploy_detail', { project, host: stepHost(step, request)?.name ?? t('net_the_host') }), nowLevel(step)];
		case 'domain':
			return domainFacts(step);
		case 'host_policy':
			return [];
	}
}

type Row = Pick<ApprovalEffect, 'headline' | 'detail' | 'mark'>;

/** What the policy steps write and restart, for one host or several. `root`: how many hosts only their root can change. */
function policyRows(policies: SetupStep[], root: number, request: SetupRequest, ticked: Record<string, boolean>): { writes: Row; starts: Row } {
	const adds = policies.map((step) => policyAdds(step, request, ticked)).filter((add) => add.projects.length + add.images.length > 0 || add.edge);
	const lines = adds.flatMap((add) => [
		...add.projects.map((project) => t('appr_add_project', { project })),
		...add.images.map((pattern) => t('appr_add_image', { pattern })),
		...(add.edge ? [t('appr_add_edge')] : [])
	]);
	if (lines.length === 0) {
		const nothing = { headline: null, detail: t('appr_starts_nothing') };
		if (policies.length > 0) return { writes: { headline: null, detail: t('appr_policy_already') }, starts: nothing };
		return {
			writes: root > 0 ? { headline: t('appr_policy_root'), detail: t('appr_policy_root_detail') } : { headline: null, detail: t('appr_policy_untouched') },
			starts: nothing
		};
	}
	const edges = adds.filter((add) => add.edge).length;
	const files = adds.length;
	const offline = policies.filter((step) => waitsForHost(step, request)).length;
	const left = [...(root > 0 ? [t('appr_policy_root_too', { count: root })] : []), ...(offline > 0 ? [t('appr_policy_offline', { count: offline })] : [])];
	if (files > 1) {
		return {
			writes: { headline: t('appr_policy_files', { count: lines.length, n: files }), detail: sentences([t('appr_policy_listed'), ...left]), mark: lines.length },
			starts: { headline: t('appr_restart_hosts', { n: files }), detail: sentences([t('appr_restart_hosts_detail'), ...(edges > 0 ? [t('appr_restart_hosts_edge', { count: edges })] : [])]) }
		};
	}
	const detail = lines.length > SPELLED_OUT ? t('appr_policy_listed') : t('appr_policy_detail', { lines: lines.join(t('common_list_separator')) });
	return {
		writes: { headline: t('appr_policy', { count: lines.length }), detail: sentences([detail, ...left]), mark: lines.length },
		starts: { headline: t('appr_restart'), detail: sentences([t('appr_restart_detail'), ...(edges > 0 ? [t('appr_restart_edge')] : [])]) }
	};
}

/** What a setup request's Approve does: the same four rows for every request, a row with nothing included. */
export function setupEffects(request: SetupRequest, ticked: Record<string, boolean>): ApprovalEffect[] {
	const acting = actingSteps(request, ticked);
	const root = rootSteps(request, ticked).length;
	const { writes, starts } = policyRows(acting.filter((step) => step.step === 'host_policy'), root, request, ticked);
	const has = (name: SetupStep['step']) => acting.some((step) => step.step === name);
	const places = [
		...(has('host_access') ? [t('appr_undo_access')] : []),
		...(has('host_policy') ? [t('appr_undo_policy')] : []),
		...(has('domain') ? [t('appr_undo_domain')] : []),
		...(has('create_project') ? [t('appr_undo_project')] : [])
	];
	const undo = [...(places.length > 0 ? [t('appr_undo', { places: places.join(t('common_list_separator')) })] : []), ...(root > 0 ? [t('appr_undo_root')] : [])];
	return [
		changesRow(acting.filter((step) => step.step !== 'host_policy'), request),
		{ key: 'writes', label: t('appr_row_writes'), ...writes },
		{ key: 'starts', label: t('appr_row_starts'), ...starts },
		{ key: 'lasts', label: t('appr_row_lasts'), headline: t('appr_lasts'), detail: sentences(undo), mark: 'time' }
	];
}
