/** Protected projects (api-v1 v1.103, docs/spec-protected-projects.md): what the Protection section says. */
import type { Changer } from './api-types';
import { t } from './i18n';
import { roleName } from './roles';
import { isRecord } from './shape';

/** What turning protection on cancels: open invites, join tokens with access to the project, and plans that wait for a yes. */
export type Revokes = { invites: number; join_tokens: number; confirmations: number };

const count = (value: unknown) => (typeof value === 'number' && Number.isInteger(value) && value > 0 ? value : 0);

/** From the challenge for turning it on; null when the API did not say. */
export function parseRevokes(payload: unknown): Revokes | null {
	const raw = isRecord(payload) ? payload.revokes : null;
	return isRecord(raw) ? { invites: count(raw.invites), join_tokens: count(raw.join_tokens), confirmations: count(raw.confirmations) } : null;
}

export function revokeLines(revokes: Revokes): string[] {
	return [
		...(revokes.invites ? [t('prot_revokes_invites', { count: revokes.invites })] : []),
		...(revokes.join_tokens ? [t('prot_revokes_tokens', { count: revokes.join_tokens })] : []),
		...(revokes.confirmations ? [t('prot_revokes_plans', { count: revokes.confirmations })] : [])
	];
}

/** "Owner", or "Admin of the organization" for someone who reaches the project only through it. */
export function changerRole(person: Changer): string {
	return person.org ? t('prot_org_role', { role: roleName(person.role) }) : roleName(person.role);
}
