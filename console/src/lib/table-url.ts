import type { Sort } from '@more-than-code/product-kit-web/data-table';
import { urlFilters, type UrlFilters } from '@more-than-code/product-kit-web/url-filters';

const TABLE_DEFAULTS = { q: '', sort: '', dir: '', page: '1' };

type TableValues = typeof TABLE_DEFAULTS;

export type TableUrl<Extra extends Record<string, string>> = UrlFilters<TableValues & Extra> & {
	/** For the kit DataTable's `bind:sort`. */
	sort: Sort;
	/** For the kit DataTable's `bind:page`, from 1. */
	page: number;
};

/**
 * A kit `DataTable`'s search, sort and page (and any `extra` filters) in the URL under the table's id: `<id>.q`,
 * `<id>.sort`, `<id>.dir`, `<id>.page`, `<id>.<extra key>`, the names the console's links already use. The kit's
 * `urlFilters` does the work; call it while a component initialises.
 */
export function tableUrl<Extra extends Record<string, string> = Record<never, string>>(id: string, extra?: Extra): TableUrl<Extra> {
	const filters = urlFilters({ ...TABLE_DEFAULTS, ...extra } as TableValues & Extra, { prefix: `${id}.` });
	const values = filters.values;
	return {
		values,
		changed: filters.changed,
		reset: filters.reset,
		get sort(): Sort {
			return values.sort ? { key: values.sort, dir: values.dir === 'desc' ? 'desc' : 'asc' } : null;
		},
		set sort(next: Sort) {
			values.sort = next?.key ?? '';
			values.dir = next?.dir ?? '';
		},
		get page(): number {
			return /^[1-9][0-9]{0,8}$/.test(values.page) ? Number(values.page) : 1;
		},
		set page(next: number) {
			values.page = String(next);
		}
	};
}

/**
 * A link in a kit `DataTable` cell: 44 px tall to tap when rows stack below 640 px, as the local table's rows were.
 * A stand-in until the kit does it (Product Kit DD l9ev); drop it then.
 */
export const CELL_LINK = 'text-primary underline-offset-4 hover:underline max-sm:inline-flex max-sm:min-h-11 max-sm:items-center';
