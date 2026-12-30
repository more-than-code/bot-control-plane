import { t } from './i18n';

/**
 * Which env source wins for a catalog image or program entry (api-v1 rule 12; programs from v1.22):
 * `env_sets` in order < `secret_env` < `env`. Keys are compared trimmed and case-sensitive.
 * Only key names are used; values never enter these notes.
 */

export type SelectedSet = { name: string; keys: readonly string[] };

/** A secret env row: its env key and the `<set>.<name>` it reads. */
export type SecretRef = { key: string; set: string; name: string };

export type Winner = { kind: 'set'; name: string } | { kind: 'secret' } | { kind: 'env' };

export type EnvOverrides = {
	/** Inline env key → what it overrides (selected sets in order, and whether a secret has it too). */
	env: Map<string, { sets: string[]; secret: boolean }>;
	/** Secret env key → the selected sets it overrides, and whether an inline row overrides it. */
	secrets: Map<string, { sets: string[]; byEnv: boolean }>;
	/** Keys in two or more selected sets, with those sets in order and the source that is used. */
	conflicts: Array<{ key: string; sets: string[]; used: Winner }>;
};

function cleanKeys(keys: readonly string[]): Set<string> {
	return new Set(keys.map((key) => key.trim()).filter((key) => key !== ''));
}

export function envOverrides(envKeys: readonly string[], secretRows: readonly SecretRef[], selected: readonly SelectedSet[]): EnvOverrides {
	const env = cleanKeys(envKeys);
	const secrets = cleanKeys(secretRows.map((row) => row.key));
	const setsByKey = new Map<string, string[]>();
	for (const set of selected) {
		for (const key of cleanKeys(set.keys)) {
			const names = setsByKey.get(key) ?? [];
			if (!names.includes(set.name)) names.push(set.name);
			setsByKey.set(key, names);
		}
	}

	const result: EnvOverrides = { env: new Map(), secrets: new Map(), conflicts: [] };
	for (const key of env) {
		const sets = setsByKey.get(key) ?? [];
		const secret = secrets.has(key);
		if (sets.length > 0 || secret) result.env.set(key, { sets, secret });
	}
	for (const row of secretRows) {
		const key = row.key.trim();
		if (key === '') continue;
		// A secret that reads the same key from a selected set is that set's value, not an override of it.
		const same = row.name.trim() === key ? row.set.trim() : null;
		const sets = (setsByKey.get(key) ?? []).filter((name) => name !== same);
		const byEnv = env.has(key);
		if (sets.length > 0 || byEnv) result.secrets.set(key, { sets, byEnv });
		else result.secrets.delete(key);
	}
	for (const [key, sets] of setsByKey) {
		if (sets.length < 2) continue;
		const used: Winner = env.has(key) ? { kind: 'env' } : secrets.has(key) ? { kind: 'secret' } : { kind: 'set', name: sets[sets.length - 1] };
		result.conflicts.push({ key, sets, used });
	}
	return result;
}

/** "A", "A and B", "A, B and C". */
export function joinNames(names: readonly string[]): string {
	if (names.length <= 1) return names.join('');
	return t('env_and', { list: names.slice(0, -1).join(t('common_list_separator')), last: names[names.length - 1] });
}

/** "env set a", "env sets a and b", "env sets a, b and the secret env", "the secret env". */
function sourceList(sets: readonly string[], secret: boolean): string {
	if (sets.length === 0) return secret ? t('env_from_secret') : '';
	const names = joinNames([...sets, ...(secret ? [t('env_from_secret')] : [])]);
	return sets.length === 1 ? t('env_from_set', { name: names }) : t('env_from_sets', { names });
}

/** The note under an inline env row, or null when the key overrides nothing. */
export function envOverrideNote(overrides: EnvOverrides, key: string): string | null {
	const hit = overrides.env.get(key.trim());
	if (!hit) return null;
	return t('env_overrides_used', { source: sourceList(hit.sets, hit.secret) });
}

/** The note under a secret env row, or null when the key overrides nothing and is not overridden. */
export function secretOverrideNote(overrides: EnvOverrides, key: string): string | null {
	const hit = overrides.secrets.get(key.trim());
	if (!hit) return null;
	if (hit.sets.length === 0) return t('env_inline_overrides');
	return t(hit.byEnv ? 'env_overrides_inline' : 'env_overrides_used', { source: sourceList(hit.sets, false) });
}

/** The line under the Env sets list once two or more are selected, in the order the API resolves them. */
export function setOrderLine(selected: readonly string[]): string | null {
	if (selected.length < 2) return null;
	return t(selected.length === 2 ? 'env_order_two' : 'env_order_many', { names: selected.join(', ') });
}

/** One note per key that two or more selected sets share. */
export function setConflictNotes(overrides: EnvOverrides): Array<{ key: string; sets: string[]; text: string }> {
	return overrides.conflicts.map(({ key, sets, used }) => {
		const where = { key, sets: joinNames(sets) };
		if (used.kind === 'env') return { key, sets, text: t('env_conflict_inline', where) };
		if (used.kind === 'secret') return { key, sets, text: t('env_conflict_secret', where) };
		return { key, sets, text: t('env_conflict_set', { ...where, used: used.name }) };
	});
}

/**
 * The source whose value a key gets in the entry's final env (api-v1 rule 12), or null when no source sets it:
 * the inline env, else the secret env, else the last selected set that has it.
 */
export function envSource(key: string, envKeys: readonly string[], secretKeys: readonly string[], selected: readonly SelectedSet[]): Winner | null {
	if (cleanKeys(envKeys).has(key)) return { kind: 'env' };
	if (cleanKeys(secretKeys).has(key)) return { kind: 'secret' };
	for (let index = selected.length - 1; index >= 0; index -= 1) {
		const set = selected[index];
		if (set && cleanKeys(set.keys).has(key)) return { kind: 'set', name: set.name };
	}
	return null;
}
