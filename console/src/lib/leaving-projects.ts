import { apiList } from './api';
import { parseMember, parseProject } from './shape';

/** The projects someone has a role in, for the question before they leave the organization (api-v1 v1.126). */
export type Leaving = {
	/** Projects where their role ends. */
	loses: string[];
	/** Projects they own, which pass to the organization's owner. */
	passes: string[];
	/** False when a list could not be read whole: there may be more. */
	whole: boolean;
};

const AT_ONCE = 4;

/** No route lists one member's projects, so this reads each project's members, a few at a time. Never rejects. */
export async function leavingProjects(fetchFn: typeof fetch, orgId: string, userId: string, signal?: AbortSignal): Promise<Leaving> {
	const loses: string[] = [];
	const passes: string[] = [];
	let whole = true;
	try {
		const projects = await apiList(fetchFn, `/v1/orgs/${encodeURIComponent(orgId)}/projects`, parseProject);
		whole = projects.omitted === 0 && !projects.truncated;
		const waiting = [...projects.items];
		const readNext = async () => {
			for (let project = waiting.shift(); project && !signal?.aborted; project = waiting.shift()) {
				try {
					const list = await apiList(fetchFn, `/v1/projects/${encodeURIComponent(project.id)}/members`, parseMember);
					const role = list.items.find((member) => member.user_id === userId)?.role;
					if (role) (role === 'owner' ? passes : loses).push(project.name);
					else if (list.omitted > 0 || list.truncated) whole = false;
				} catch {
					whole = false;
				}
			}
		};
		await Promise.all(Array.from({ length: AT_ONCE }, readNext));
	} catch {
		whole = false;
	}
	const byName = (a: string, b: string) => a.localeCompare(b);
	return { loses: loses.sort(byName), passes: passes.sort(byName), whole };
}
