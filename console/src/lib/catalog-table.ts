/** The Catalog & services table on the kit `DataTable` (product-kit phase 3, DD 0t9w): filter, sort and page. */

import { effectiveSort, pageRows, searchRows, sortRows, type Column, type Sort } from '@more-than-code/product-kit-web/data-table';
import { CATALOG_KINDS, catalogKindOf, LAST_DEPLOYED_SORT, type CatalogKind } from './catalog';
import { BUILT_IN_KIND } from './built-in';
import type { CatalogRow } from './catalog-copies';

export const CATALOG_PAGE_SIZE = 25;

/**
 * The order with no sort chosen: Last deployed, newest first, once the API says when entries were deployed
 * (api-v1 v1.52); before that, the order the API gave.
 */
export function catalogDefaultSort(entries: readonly { last_deployed_at?: string | null }[]): Sort {
	return entries.some((entry) => entry.last_deployed_at !== undefined) ? { key: LAST_DEPLOYED_SORT, dir: 'desc' } : null;
}

/** A `catalog.kind` value that names a kind; anything else is no filter. */
export function catalogKindFilter(raw: string): CatalogKind | typeof BUILT_IN_KIND | null {
	if (raw === BUILT_IN_KIND) return BUILT_IN_KIND;
	return CATALOG_KINDS.find((kind) => kind === raw) ?? null;
}

/** The rows a search and a Kind filter leave, in their order. */
export function catalogShownRows(
	rows: readonly CatalogRow[],
	columns: readonly Column<CatalogRow>[],
	q: string,
	kind: CatalogKind | typeof BUILT_IN_KIND | null
): CatalogRow[] {
	const kinded = kind == null ? rows : rows.filter((row) => catalogKindOf(row.entry) === kind);
	return searchRows(kinded, columns, q);
}

/** The rows sorted as the kit table sorts them, and the page on view (clamped into range). */
export function catalogView<Row>(
	rows: readonly Row[],
	columns: readonly Column<Row>[],
	sort: Sort,
	defaultSort: Sort,
	page: number
): { sorted: Row[]; rows: Row[]; page: number } {
	const sorted = sortRows(rows, columns, effectiveSort(columns, sort, defaultSort));
	const window = pageRows(sorted, page, CATALOG_PAGE_SIZE);
	return { sorted, rows: window.rows, page: window.page };
}

/** The page (from 1) that shows the first row that matches, or null when none does. */
export function rowPageOf<Row>(sorted: readonly Row[], match: (row: Row) => boolean, size: number): number | null {
	const index = sorted.findIndex(match);
	return index < 0 ? null : Math.floor(index / size) + 1;
}
