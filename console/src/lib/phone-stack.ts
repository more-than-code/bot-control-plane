import type { Attachment } from 'svelte/attachments';

/**
 * Stacked table rows (docs/spec-console-phone.md §3.3). Below sm the phone block in `src/app.css` lays each row
 * of a table inside `[data-phone-stack]` out as a block: the title cell first, then "Label value" pairs, the
 * actions at the end. Callers render their own cells, so this marks each cell from the table's columns:
 * `data-stack` is `title`, `field` (with `data-label`), `actions` (a column with no visible label) or `wide`
 * (a cell that spans columns). A field with nothing in it, or only "n/a", gets `data-stack-empty` and is left
 * out; a caller hides a field that the row's actions already show with `data-stack-skip`. The table, its rows
 * and cells get their roles, so a screen reader still reads a table.
 */
export type StackColumn = { label: string; srLabel?: boolean; phoneTitle?: boolean };

/** The title column: the one marked `phoneTitle`, else the first with a visible label, else the first. */
export function stackTitleIndex(columns: readonly StackColumn[]): number {
	const marked = columns.findIndex((column) => column.phoneTitle);
	if (marked >= 0) return marked;
	const labelled = columns.findIndex((column) => !column.srLabel);
	return labelled >= 0 ? labelled : 0;
}

/** What each cell of a row is, by column index. */
export function stackKinds(columns: readonly StackColumn[]): Array<{ kind: 'title' | 'field' | 'actions'; label: string }> {
	const title = stackTitleIndex(columns);
	return columns.map((column, index) => ({
		kind: index === title ? 'title' : column.srLabel ? 'actions' : 'field',
		label: column.label
	}));
}

/** What `markCell` needs of a cell, so a test can pass a plain object. */
export type StackCell = Pick<HTMLElement, 'hasAttribute' | 'setAttribute' | 'toggleAttribute' | 'dataset' | 'childElementCount' | 'textContent' | 'tagName'>;

/** A field with nothing to say: no text and no element, or only the "n/a" placeholder. */
export function isEmptyField(cell: Pick<StackCell, 'childElementCount' | 'textContent'>): boolean {
	const text = (cell.textContent ?? '').trim();
	return text === 'n/a' || (text === '' && cell.childElementCount === 0);
}

/**
 * Marks one cell of a row. The explicit role keeps the cell a table cell for a screen reader when the phone
 * block changes its `display` (some browsers drop table semantics then).
 */
export function markCell(cell: StackCell, kind: { kind: 'title' | 'field' | 'actions'; label: string } | undefined): void {
	cell.setAttribute('role', cell.tagName === 'TH' ? 'rowheader' : 'cell');
	if (cell.hasAttribute('colspan')) {
		cell.dataset.stack = 'wide';
		return;
	}
	if (!kind) return;
	cell.dataset.stack = kind.kind;
	if (kind.kind === 'field') {
		cell.dataset.label = kind.label;
		cell.toggleAttribute('data-stack-empty', isEmptyField(cell));
	}
}

export function stackRows(columns: readonly StackColumn[]): Attachment<HTMLElement> {
	const kinds = stackKinds(columns);
	return (node) => {
		const apply = () => {
			for (const row of node.querySelectorAll('tbody > tr')) {
				// A table nested in a cell keeps its own layout.
				if (row.closest('[data-phone-stack]') !== node || row.closest('table')?.parentElement?.closest('table')) continue;
				row.setAttribute('role', 'row');
				row.parentElement?.setAttribute('role', 'rowgroup');
				row.closest('table')?.setAttribute('role', 'table');
				Array.from(row.children).forEach((cell, index) => {
					if (cell instanceof HTMLElement) markCell(cell, kinds[index]);
				});
			}
		};
		apply();
		const observer = new MutationObserver(apply);
		observer.observe(node, { childList: true, subtree: true, characterData: true });
		return () => observer.disconnect();
	};
}
