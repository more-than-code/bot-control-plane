import { t } from './i18n';
import { actingSteps, isOpenStep, stepHost, waitingEdges, type EdgeRoute, type SetupRequest, type SetupStep } from './setup-request';

/**
 * The host's edge on the setup page (api-v1 v1.111, docs/spec-setup-edge-on.md): the addresses that go live on a host, and
 * what the edge does after Approve. All of it is the API's page data at this moment; the agent writes none of it.
 */

/** Whether a policy step starts the edge by itself: the host's switch is on, and the step adds the line it waits for. */
export function startsEdge(step: SetupStep): boolean {
	return step.step === 'host_policy' && step.edge_starts;
}

export type EdgeAddresses = {
	host: string;
	/** Null: could not be read. */
	routes: EdgeRoute[] | null;
	/** How many of them belong to a project this request is not about. */
	others: number;
};

/** The addresses per host that Approve puts on the internet, for every project on it. After Approve, those of the steps that ran. */
export function edgeAddresses(request: SetupRequest, ticked: Record<string, boolean>, open: boolean): EdgeAddresses[] {
	const starting = open
		? [...actingSteps(request, ticked), ...waitingEdges(request, ticked)].filter((step) => step.step === 'host_edge' || startsEdge(step))
		: request.steps.filter((step) => step.step === 'host_edge' && step.state === 'done');
	return starting.map((step) => ({
		host: stepHost(step, request)?.name ?? t('net_the_host'),
		routes: step.routes,
		others: (step.routes ?? []).filter((route) => !request.projects.some((project) => project.project_id === route.project_id)).length
	}));
}

/** What the edge of a step that has run does now: a sentence, the API's own reason, and whether a later read can differ. */
export type EdgeResult = { text: string; detail: string | null; again: boolean };

export function edgeResult(step: SetupStep): EdgeResult | null {
	if (step.step !== 'host_edge' || isOpenStep(step) || step.state === 'skipped') return null;
	const state = step.edge_state;
	if (!state) return { text: t('setup_edge_unread'), detail: null, again: true };
	const detail = state.detail || null;
	switch (state.status) {
		case 'applied':
			return { text: t('setup_edge_applied'), detail, again: false };
		case 'pending':
			return { text: t('setup_edge_pending'), detail, again: true };
		case 'error':
			return { text: t('setup_edge_error'), detail, again: true };
		case 'off':
			return { text: t('setup_edge_off'), detail, again: false };
	}
}
