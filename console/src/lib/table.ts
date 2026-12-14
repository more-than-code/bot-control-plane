/** The project Catalog & services table's URL state (`catalog.q` and the rest, through the kit url-filters). */

import { SEARCH_MAX } from './table-query';

/** Table id of the project Catalog & services tab; its search is `catalog.q`. */
export const CATALOG_TABLE_ID = 'catalog';

export function tableParam(id: string, key: 'q' | 'sort' | 'dir' | 'page' | 'host' | 'edit' | 'logs'): string {
	return `${id}.${key}`;
}

/** Blank, NUL, and over-long searches become the default (no search). */
export function readSearch(raw: string | null): string {
	if (raw == null) return '';
	const trimmed = raw.trim();
	if (trimmed === '' || trimmed.includes('\0') || trimmed.length > SEARCH_MAX) return '';
	return trimmed;
}
