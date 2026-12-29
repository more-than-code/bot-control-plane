/**
 * Links that open one saved env key where it is kept (DD 8vxp): a shared env set's key on the project's Settings, an
 * entry's private key or plain value (api-v1 v1.128) in that entry's Edit drawer. They only point at the key's row; nothing is shown or changed until
 * the person presses a button there.
 */
import { isCatalogName } from './catalog';
import { envLinkNote } from './env-generate';
import { t } from './i18n';
import { privateSetEntry, type PrivateKey } from './private-keys';

/** `catalog.key`: a private key, or a key of the own `env`, of `catalog.q`'s entry; it opens that entry's Edit drawer on the key. */
export const CATALOG_KEY_PARAM = 'catalog.key';

const ENV_KEY = /^[A-Z_][A-Z0-9_]{0,63}$/;

/** Where a filled value is kept, or null when neither page holds it. `set` decides: `entry` names a private set's entry, or the entry whose own `env` holds a plain value (`set` is ''). */
export function savedValueHref(saved: { project_id: string; set: string; entry: string; key: string }): string | null {
	const project = `/projects/${saved.project_id}`;
	if (saved.set === '' || saved.set.startsWith('@')) {
		const entry = saved.entry !== '' ? saved.entry : privateSetEntry(saved.set);
		return entry == null ? null : `${project}?${new URLSearchParams({ tab: 'catalog', 'catalog.q': entry, [CATALOG_KEY_PARAM]: saved.key })}`;
	}
	return `${project}?${new URLSearchParams({ tab: 'settings', 'env.set': saved.set, 'env.key': saved.key, 'env.do': 'view' })}#env-sets`;
}

/** What a `catalog.key` link asks for, or null when a part is missing or malformed (the link is ignored). */
export function savedKeyRequest(search: URLSearchParams): { entry: string; key: string } | null {
	const key = search.get(CATALOG_KEY_PARAM) ?? '';
	const entry = search.get('catalog.q') ?? '';
	return ENV_KEY.test(key) && isCatalogName(entry) ? { entry, key } : null;
}

/** The current URL without `catalog.key`; every other param stays. */
export function withoutSavedKey(url: URL): string {
	const params = new URLSearchParams(url.searchParams);
	params.delete(CATALOG_KEY_PARAM);
	const qs = params.toString();
	return qs ? `${url.pathname}?${qs}` : url.pathname;
}

/** What the drawer says beside the link's key, or in its place when the entry no longer has it. */
export function savedKeyNote(entry: string, key: string, keys: readonly PrivateKey[]): { tone: 'info' | 'error'; text: string } {
	if (!keys.some((row) => row.key === key)) return { tone: 'error', text: t('secrets_link_gone', { key, entry }) };
	return envLinkNote({ set: `@${entry}`, key, action: 'view' }, keys);
}
