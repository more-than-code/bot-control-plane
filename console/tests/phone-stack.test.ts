import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { PROCESS_COLUMNS } from '../src/lib/host-view.ts';
import { isEmptyField, markCell, stackKinds, stackTitleIndex, type StackCell } from '../src/lib/phone-stack.ts';

// docs/spec-console-phone.md §3.3, PR 2: table rows stack below sm.

const read = (path: string) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

/** A stand-in for a table cell: the few members `markCell` touches. */
function cell(input: { text?: string; children?: number; colspan?: boolean; tag?: string } = {}) {
	const attrs = new Map<string, string>();
	if (input.colspan) attrs.set('colspan', '4');
	const fake = {
		tagName: input.tag ?? 'TD',
		textContent: input.text ?? '',
		childElementCount: input.children ?? 0,
		dataset: {} as Record<string, string | undefined>,
		hasAttribute: (name: string) => attrs.has(name),
		setAttribute: (name: string, value: string) => void attrs.set(name, value),
		toggleAttribute: (name: string, force?: boolean) => {
			if (force) attrs.set(name, '');
			else attrs.delete(name);
			return Boolean(force);
		}
	};
	return { fake: fake as unknown as StackCell, attrs, dataset: fake.dataset };
}

describe('stacked rows: marking the cells', () => {
	const field = { kind: 'field', label: 'Started' } as const;

	test('a field gets its label; one with nothing in it, or only n/a, is left out', () => {
		const full = cell({ text: ' 06 Dec 2026 ' });
		markCell(full.fake, field);
		assert.deepEqual({ ...full.dataset }, { stack: 'field', label: 'Started' });
		assert.equal(full.attrs.has('data-stack-empty'), false);
		for (const empty of [cell(), cell({ text: '  ' }), cell({ text: ' n/a ', children: 1 })]) {
			markCell(empty.fake, field);
			assert.equal(empty.attrs.has('data-stack-empty'), true);
		}
		// An element with no text (an icon, a control) is content.
		assert.equal(isEmptyField({ textContent: '', childElementCount: 1 }), false);
		// A cell that fills in later is shown again.
		const later = cell();
		markCell(later.fake, field);
		(later.fake as { textContent: string }).textContent = 'ready';
		markCell(later.fake, field);
		assert.equal(later.attrs.has('data-stack-empty'), false);
	});

	test('title and actions cells are marked without a label; a spanning cell is wide; a cell past the columns is left', () => {
		const title = cell({ text: 'web' });
		markCell(title.fake, { kind: 'title', label: 'Name' });
		assert.deepEqual({ ...title.dataset }, { stack: 'title' });
		const actions = cell({ children: 2 });
		markCell(actions.fake, { kind: 'actions', label: 'Actions' });
		assert.deepEqual({ ...actions.dataset }, { stack: 'actions' });
		const wide = cell({ text: 'No rows', colspan: true });
		markCell(wide.fake, field);
		assert.deepEqual({ ...wide.dataset }, { stack: 'wide' });
		const extra = cell({ text: 'x' });
		markCell(extra.fake, undefined);
		assert.deepEqual({ ...extra.dataset }, {});
	});

	test('cells, rows and the table keep table roles when the phone block changes their display', () => {
		const td = cell({ text: 'x' });
		markCell(td.fake, field);
		assert.equal(td.attrs.get('role'), 'cell');
		const th = cell({ text: 'x', tag: 'TH' });
		markCell(th.fake, field);
		assert.equal(th.attrs.get('role'), 'rowheader');
		const source = read('src/lib/phone-stack.ts');
		assert.match(source, /row\.setAttribute\('role', 'row'\);/);
		assert.match(source, /row\.parentElement\?\.setAttribute\('role', 'rowgroup'\);/);
		assert.match(source, /row\.closest\('table'\)\?\.setAttribute\('role', 'table'\);/);
	});

	test('a network with no entries says None in a stacked row too, not a missing field (DD 9xq5)', () => {
		assert.match(read('src/routes/projects/[id]/NetworksCard.svelte'), /key: 'entries', label: 'Entries', value: \(row\) => row\.entries\.join\(', '\) \|\| 'None'/);
	});

	test('a member row leaves the Role field out where the role select already shows it', () => {
		// On the kit table (phase 3) a blank column value leaves the stacked field out.
		for (const file of ['src/routes/projects/[id]/MembersSection.svelte', 'src/routes/orgs/[id]/OrgMembersSection.svelte'])
			assert.match(read(file), /value: \(member\) => \(canAdmin && member\.role !== 'owner' \? '' : member\.role\)/, file);
	});
});

describe('stacked rows: which cell is what', () => {
	test('the title is the marked column, else the first with a visible label', () => {
		assert.equal(stackTitleIndex([{ label: 'Name' }, { label: 'Role' }]), 0);
		assert.equal(stackTitleIndex([{ label: 'Open', srLabel: true }, { label: 'Name' }, { label: 'Role' }]), 1);
		assert.equal(stackTitleIndex([{ label: 'PID' }, { label: 'Process', phoneTitle: true }]), 1);
		assert.equal(stackTitleIndex([{ label: 'Actions', srLabel: true }]), 0);
	});

	test('a column without a visible label holds the actions; the rest are labelled fields', () => {
		assert.deepEqual(stackKinds([{ label: 'Name' }, { label: 'Role' }, { label: 'Actions', srLabel: true }]), [
			{ kind: 'title', label: 'Name' },
			{ kind: 'field', label: 'Role' },
			{ kind: 'actions', label: 'Actions' }
		]);
	});

	test('Processes rows are titled by the process name, not the PID', () => {
		const kinds = stackKinds(PROCESS_COLUMNS);
		assert.equal(kinds.find((item) => item.kind === 'title')?.label, 'Process');
		assert.equal(kinds[0].kind, 'field');
		assert.match(read('src/routes/hosts/[id]/OverviewTab.svelte'), /\{ key: 'process', label: 'Process', phoneTitle: true[,}]/);
	});
});

describe('stacked rows: DataTable and the stylesheet', () => {
	const table = read('src/lib/components/DataTable.svelte');
	const css = read('src/app.css');
	const block = css.slice(css.indexOf('@media (max-width: 639.98px)'));

	test('DataTable stacks unless a column is hidden below sm (the catalog keeps its own phone layout)', () => {
		assert.match(table, /const stack = \$derived\(!columns\.some\(\(column\) => column\.hideBelowSm\)\);/);
		assert.match(table, /<div data-phone-stack=\{stack \? '' : undefined\} \{@attach stack \? stackRows\(columns\) : undefined\}>\s*<Table\.Root/);
		// Only the catalog still hides columns on a phone.
		for (const file of ['src/routes/hosts/[id]/ConfigFilesTab.svelte', 'src/routes/hosts/[id]/DiskUsageCard.svelte'])
			assert.doesNotMatch(read(file), /hideBelowSm|max-sm:hidden/, file);
		assert.match(read('src/routes/projects/[id]/CatalogSection.svelte'), /hideBelowSm: true/);
	});

	test('the Sort sheet lists the sortable columns as the header links do, below sm only', () => {
		assert.match(table, /\{#if sortable\.length > 0\}\s*<PhoneSheet\s+bind:open=\{sortOpen\}\s+title="Sort"/);
		assert.match(table, /triggerClass=\{cn\(buttonVariants\(\{ variant: 'outline', size: 'sm' \}\), '[^']*\bsm:hidden\b[^']*'\)\}/);
		assert.match(table, /\{#each sortable as column \(column\.key\)\}\s*<a href=\{sortLink\(column\)\} class=\{SHEET_ROW\} aria-label=\{sortName\(column\)\}/);
	});

	test('the phone block lays a marked row out as a block and hides the header and empty fields', () => {
		assert.match(block, /\[data-phone-stack\] > \[data-slot='table-container'\] > table > thead \{\s*display: none;/);
		assert.match(block, /> tbody > tr \{\s*display: flex;\s*flex-wrap: wrap;/);
		assert.match(block, /td\[data-stack='title'\] \{\s*order: -1;\s*flex: 1 1 100%;/);
		assert.match(block, /td\[data-stack='field'\]:is\(\[data-stack-empty\], \[data-stack-skip\]\) \{\s*display: none;/);
		// A link inside a field, and a breadcrumb link, is a 44 px target, like the title's.
		assert.match(block, /td\[data-stack='field'\] a,\s*\[data-slot='breadcrumb-link'\] \{\s*display: inline-flex;\s*min-height: 2\.75rem;/);
		assert.match(block, /td\[data-stack='field'\]::before \{\s*content: attr\(data-label\) ' ';/);
		assert.match(block, /td\[data-stack='actions'\] \{\s*order: 1;\s*margin-left: auto;/);
		// The rules are scoped to direct children, so a table nested in a cell is untouched.
		assert.doesNotMatch(block, /\[data-phone-stack\] table\b/);
		assert.equal((css.match(/@media \(max-width/g) ?? []).length, 1);
	});

	test('env set keys stack the same way', () => {
		const env = read('src/routes/projects/[id]/EnvSetTable.svelte');
		assert.match(env, /data-phone-stack \{@attach stackRows\(ENV_COLUMNS\)\}/);
		assert.match(env, /const ENV_COLUMNS = \[\{ label: 'Key' \}, \{ label: 'Value' \}, \{ label: 'Kind' \}, \{ label: 'Actions', srLabel: true \}\];/);
	});
});
