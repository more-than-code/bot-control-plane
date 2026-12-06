import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { PROCESS_COLUMNS } from '../src/lib/host-view.ts';
import { stackKinds, stackTitleIndex } from '../src/lib/phone-stack.ts';

// docs/spec-console-phone.md §3.3, PR 2: table rows stack below sm.

const read = (path: string) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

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
		assert.match(read('src/routes/hosts/[id]/OverviewTab.svelte'), /\{ key: 'process', label: 'Process', phoneTitle: true \}/);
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
		assert.match(block, /td\[data-stack='field'\]\[data-stack-empty\] \{\s*display: none;/);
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
