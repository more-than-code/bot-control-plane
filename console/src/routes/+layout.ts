import { error, isHttpError, isRedirect, redirect } from '@sveltejs/kit';
import { apiCall, isSignedOut } from '$lib/api';
import { avatarSrc } from '@more-than-code/product-kit-web/account-menu';
import { latestVersion } from '$lib/changelog-entries';
import { readCookie } from '$lib/cookies';
import { isDemoPage, parseDemo, type Demo } from '$lib/demo';
import { startLanguage } from '$lib/i18n';
import { isPublicPage } from '$lib/public-pages';
import { signinLocation } from '$lib/safe-next';
import { parseMe, type ProblemEmails } from '$lib/shape';
import type { Org, Project } from '$lib/api-types';
import { parseTimeZone, systemTimeZone, TIME_ZONE_COOKIE } from '$lib/time-zone';
import type { LayoutLoad } from './$types';

/** A static app the API serves (spec-console-embedded §4.3): every page renders in the browser. */
export const ssr = false;
export const prerender = false;

export type ShellData = {
	user: { id: string; name: string; email: string; avatarUrl: string | null } | null;
	orgs: Array<{ id: string; name: string; role: Org['role']; personal?: boolean; /** The unique name, which the account keeps when it becomes an organization. */ handle?: string | null; /** What the account is called (api-v1 v1.131). */ account?: Org['account'] }>;
	projects: Array<{ id: string; name: string; slug?: string; org_id: string | null; org_name: string | null; role: Project['role']; via: Project['via']; protected?: boolean; created_at: string }>;
	timeZone: string;
	whatsNew: { version: string | null } | null;
	/** The enrol server URL from `/v1/me` (api-v1 v1.71), checked by `acceptedServerUrl`; null when absent. */
	agentServerUrl?: string | null;
	/** The MCP address from `/v1/me` (api-v1 v1.108), checked by `acceptedMcpUrl`; null when the server has none. */
	mcpUrl?: string | null;
	/** The switch for emails about host problems (api-v1 v1.95). */
	problemEmails?: ProblemEmails | null;
	/** The language of the emails to this person (api-v1 v1.106); null while none is saved. */
	language?: string | null;
	/** This account owns the server, so its account menu has Users and Server settings (api-v1 v1.98, v1.102). */
	owner?: boolean;
	/** The server takes reports about Deploybot (api-v1 v1.115), so Help and feedback shows the form. */
	reports?: boolean;
	/** It keeps a small copy of the pictures sent with them (api-v1 v1.136), so My reports shows them. */
	reportPictures?: boolean;
	/** The support agent answers this account (api-v1 v1.116), so the header has the assistant. */
	assistant?: boolean;
	/** The assistant may prepare changes for this person (api-v1 v1.124). */
	assistantActions?: boolean;
	/** The public demo's visitor (`$lib/demo`); never set on the real console. */
	demo?: Demo | null;
};

/**
 * The shell's data from the session's `/v1/me` (spec-console-embedded §9 PR 7b): the user, and the header's
 * Org ▾ / Project ▾ (spec-header-org-project-bell §3.1). Signed out, every page but the public ones goes to sign-in and back.
 * The path is read untracked, so a navigation does not read `/v1/me` again; `invalidateAll` does.
 */
export const load: LayoutLoad = async ({ fetch, url, untrack }): Promise<ShellData> => {
	await startLanguage();
	const timeZone = parseTimeZone(readCookie(TIME_ZONE_COOKIE)) ?? systemTimeZone();
	const signedOut: ShellData = { user: null, orgs: [], projects: [], timeZone, whatsNew: null, agentServerUrl: null, mcpUrl: null, problemEmails: null };
	const path = untrack(() => url.pathname);
	const pageUrl = untrack(() => new URL(url.href));
	let me: ReturnType<typeof parseMe>;
	let demo: Demo | null;
	try {
		const answer = await apiCall(fetch, '/v1/me');
		me = parseMe(answer);
		demo = parseDemo(answer, isDemoPage(), performance.now());
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		if (isPublicPage(path)) return signedOut;
		// The demo app has no sign-in page: its start page says that the visit is over.
		if (isSignedOut(err) && isDemoPage()) {
			location.replace('/');
			return new Promise<never>(() => {});
		}
		if (isSignedOut(err)) redirect(303, signinLocation(pageUrl));
		error(503, 'Sign-in is temporarily unavailable.');
	}
	if (!me) {
		if (isPublicPage(path)) return signedOut;
		error(503, 'Sign-in is temporarily unavailable.');
	}
	const user = { id: me.user.id, name: me.user.name, email: me.user.email, avatarUrl: avatarSrc(me.user.avatar_url) };
	const orgs = me.orgs.map((org) => ({ id: org.id, name: org.name, role: org.role, personal: org.personal === true, handle: org.handle, account: org.account ?? null }));
	const projects = me.projects.map((project) => ({
		id: project.id,
		name: project.name,
		// The approval pages compare it with the host's own rules ($lib/project-grants).
		slug: project.slug,
		org_id: project.org_id,
		org_name: project.org_name ?? null,
		// The project page's role checks read it in the browser (spec-console-embedded §9 PR 4).
		role: project.role,
		// The approve pages say in which role the person approves ($lib/approval-who).
		via: project.via,
		protected: project.protected === true,
		// And how new the project is ($lib/setup-after).
		created_at: project.created_at
	}));
	// "What's new" in the account menu is a plain link with the version; unread releases are on the bell.
	return { user, orgs, projects, timeZone, whatsNew: { version: latestVersion() }, agentServerUrl: me.agentServerUrl, mcpUrl: me.mcpUrl, problemEmails: me.problemEmails, language: me.language, owner: me.owner, reports: me.reports, reportPictures: me.reportPictures, assistant: me.assistant, assistantActions: me.assistantActions, demo };
};
