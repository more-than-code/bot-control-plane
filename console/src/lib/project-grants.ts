/**
 * The project access picked while approving a host (api-v1 v1.146, docs/spec-approve-several-projects.md): none, one or
 * several projects, each with its own level. Both approval pages use it (`/enroll` and `/enroll/<id>`).
 */
import type { AccessLevel, Host, Project } from './api-types';
import { sentences } from './approval-effects';
import { missingFromAllowlist } from './host-access';
import { t } from './i18n';
import { visibleName } from './request-shape';
import { isUuid } from './validate';

export const ACCESS_LEVELS = ['deploy', 'metrics'] as const satisfies readonly AccessLevel[];

export type Grant = { project_id: string; level: AccessLevel };
/** A project the person can pick, by the name the page shows. */
export type GrantProject = { id: string; name: string };
/** What the layout knows about the person's projects. */
export type KnownProject = Pick<Project, 'id' | 'protected'> & { slug?: string };
/** One picked project, as the page names it. */
export type NamedGrant = { name: string; level: AccessLevel };

/** The form field that carries one picked project; it repeats. */
export const GRANT_FIELD = 'grant';

export function grantValue(grant: Grant): string {
	return `${grant.project_id}:${grant.level}`;
}

/** The picked projects a form sends, or null when one of them is broken or named twice. */
export function formGrants(form: FormData): Grant[] | null {
	const grants: Grant[] = [];
	for (const raw of form.getAll(GRANT_FIELD)) {
		const [project_id, name, more] = typeof raw === 'string' ? raw.split(':') : [];
		const level = ACCESS_LEVELS.find((known) => known === name);
		if (!project_id || !isUuid(project_id) || !level || more !== undefined || grants.some((grant) => grant.project_id === project_id)) return null;
		grants.push({ project_id, level });
	}
	return grants;
}

/** Two projects of one organization may have the same name: those also show their slug. */
export function grantProjects(projects: readonly GrantProject[], all: readonly KnownProject[]): GrantProject[] {
	return projects.map(({ id, name }) => {
		const slug = projects.some((other) => other.id !== id && other.name === name) ? all.find((project) => project.id === id)?.slug : undefined;
		return { id, name: slug ? t('enroll_project_slug', { project: name, slug }) : name };
	});
}

/** The ticked projects in the list's order. One already picked keeps its level, a new one gets Deploy. */
export function pickGrants(projects: readonly GrantProject[], ids: readonly string[], before: readonly Grant[]): Grant[] {
	return projects.filter(({ id }) => ids.includes(id)).map(({ id }) => before.find((grant) => grant.project_id === id) ?? { project_id: id, level: 'deploy' });
}

export function sameGrants(a: readonly Grant[], b: readonly Grant[]): boolean {
	return a.length === b.length && a.every((grant) => b.some((other) => other.project_id === grant.project_id && other.level === grant.level));
}

export function namedGrants(grants: readonly Grant[], projects: readonly GrantProject[]): NamedGrant[] {
	return grants.flatMap(({ project_id, level }) => {
		const project = projects.find((item) => item.id === project_id);
		return project ? [{ name: project.name, level }] : [];
	});
}

/** Every name in quotation marks: “Shop”, “Invoices”. Never shortened to "and 2 more". */
export function quotedNames(names: readonly string[]): string {
	return names.map((name) => t('enroll_project_quoted', { project: visibleName(name) })).join(t('common_list_separator'));
}

/** Why Approve asks for the passkey: the picked projects that are protected, or null. */
export function grantPasskeyCause(grants: readonly Grant[], projects: readonly GrantProject[], all: readonly KnownProject[]): string | null {
	const names = projects.filter(({ id }) => grants.some((grant) => grant.project_id === id) && all.find((project) => project.id === id)?.protected).map(({ name }) => visibleName(name));
	return names.length > 0 ? sentences(names.map((project) => t('enroll_passkey_cause', { project }))) : null;
}

/** The host's own rules are not known until its agent has reported them. */
export function rulesUnknown(host: Pick<Host, 'programs' | 'access'> | null): boolean {
	return host != null && host.programs == null && (host.access ?? []).some((row) => row.level === 'deploy');
}

/** The projects with Deploy access that the host's own rules (runner.toml) do not list yet: their deploys would be refused. */
export function missingRules(host: Pick<Host, 'programs' | 'access'>, all: readonly KnownProject[]): Array<{ name: string; slug: string }> {
	return (host.access ?? []).flatMap((row) => {
		const slug = all.find((project) => project.id === row.project_id)?.slug;
		return slug && missingFromAllowlist(host.programs, row.level, slug) ? [{ name: row.project_name, slug }] : [];
	});
}
