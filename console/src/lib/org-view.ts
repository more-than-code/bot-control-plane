import type { OrgRole } from './api-types';
import type { DomainPlan } from './edge-routes';
import type { HandleRefusal } from './org-handle';

/** Org page tabs (spec-organizations §4.3). Hosts and Settings are for org owners and admins. */
export type OrgScope = 'projects' | 'hosts' | 'members' | 'settings';

/** The focusable wrapper around an org section's error Notice: a failed confirm closes and focuses it. */
export const ORG_ERROR_ID = 'org-section-error';

/** Unknown or not-allowed tab values fall back to Projects. The old Join tokens tab (`tokens`) opens Hosts. */
export function orgTabOf(value: string | null, canAdmin: boolean): OrgScope {
	if (value === 'members') return 'members';
	if (value === 'tokens') return canAdmin ? 'hosts' : 'projects';
	if (value === 'hosts' || value === 'settings') return canAdmin ? value : 'projects';
	return 'projects';
}

/** Roles an org admin may give: the owner changes only through a transfer. */
export const ORG_MEMBER_ROLES = ['admin', 'member'] as const satisfies readonly OrgRole[];

export function cleanOrgMemberRole(value: string): 'admin' | 'member' | null {
	return value === 'admin' || value === 'member' ? value : null;
}

/** An org form action's result. `field` names the dialog whose message it is. */
export type OrgActionData = {
	scope?: OrgScope;
	message?: string | null;
	field?: 'addMember' | 'createProject' | 'addDomain' | 'domain' | 'domainVerified' | 'assignments' | 'renameHost' | 'handle' | 'saveStorage' | 'removeStorage';
	/** A storage refusal that asks for the passkey check (api-v1 v1.91). */
	stepUp?: boolean;
	/** The refusal of a `handle` form (api-v1 v1.85), worded by the kit's name field. */
	handleError?: HandleRefusal | null;
	/** The host a `renameHost` message belongs to (api-v1 v1.38): its Rename dialog opens again with it. */
	hostId?: string | null;
	/** The domain a `domain` or `assignments` message belongs to, or that `domainVerified` just verified (api-v1 v1.35). */
	domainId?: string | null;
	/** A domain's Delete plan (202), shown in its row with Confirm. */
	domainPlan?: DomainPlan;
};
