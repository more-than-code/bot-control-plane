import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { afterEach, describe, test } from 'node:test';
import { render } from 'svelte/server';
import CutText from '../src/lib/components/CutText.svelte';
import RowMenu from '../src/lib/components/RowMenu.svelte';
import { forcePhone, watchKeyboard } from '../src/lib/phone.ts';
import { entryMenuItems, sheetItemLabel } from '../src/lib/row-menu.ts';

// docs/spec-console-phone.md, PR 3: row menus as sheets, dialogs from the bottom, cut text, tooltips.

const read = (path: string) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

afterEach(() => forcePhone(null));

describe('row menu sheet (§3.1)', () => {
	test('an item drops the name the sheet title already says', () => {
		assert.equal(sheetItemLabel('Deploy api', ['api']), 'Deploy');
		assert.equal(sheetItemLabel('Start api on us1', ['api on us1', 'web']), 'Start');
		assert.equal(sheetItemLabel('Rename web', ['api on us1', 'web']), 'Rename');
		assert.equal(sheetItemLabel('Copy digest', ['api on us1']), 'Copy digest');
		// Only a whole trailing name is dropped, and never the whole label.
		assert.equal(sheetItemLabel('Deploy myapi', ['api']), 'Deploy myapi');
		assert.equal(sheetItemLabel('api', ['api']), 'api');
		assert.equal(sheetItemLabel('Deploy api', ['']), 'Deploy api');
	});

	test('the ⋯ button opens a sheet on a phone and the dropdown on a wide screen, under the same name', () => {
		const items = entryMenuItems({ name: 'api', deploy: true, edit: true, owner: true });
		const props = { id: 'menu-api', label: 'More actions for api', subject: 'api', items, onSelect: () => {} };
		const wide = render(RowMenu, { props }).body;
		assert.match(wide, /data-slot="dropdown-menu-trigger"/);
		forcePhone(true);
		const small = render(RowMenu, { props }).body;
		assert.match(small, /data-slot="sheet-trigger"/);
		assert.doesNotMatch(small, /data-slot="dropdown-menu-trigger"/);
		for (const html of [wide, small]) {
			assert.match(html, /id="menu-api"/);
			assert.match(html, /aria-label="More actions for api"/);
			assert.match(html, /data-row-menu="deploy edit clone permissions delete"/);
		}
	});

	test('the chosen action runs after the sheet has closed; a blocked item says why and does nothing', () => {
		const source = read('src/lib/components/RowMenu.svelte');
		assert.match(source, /title=\{subject \?\? label\}/);
		assert.match(source, /onCloseComplete=\{sheetClosed\}/);
		assert.match(source, /function sheetClosed\(\) \{\s*const key = chosen;\s*chosen = null;\s*if \(key\) onSelect\(key\);/);
		assert.match(source, /if \(item\.disabledReason == null\) choose\(item\.key\);/);
		assert.match(source, /\{#if item\.disabledReason\}<span class="text-sm">\{item\.disabledReason\}<\/span>\{\/if\}/);
		assert.match(source, /item\.destructive && 'text-destructive'/);
		// The full label stays the accessible name.
		assert.match(source, /aria-label=\{item\.label\}/);
	});

	test('the catalog rows name their sheet', () => {
		assert.match(read('src/routes/projects/[id]/CatalogEntryRow.svelte'), /subject=\{entry\.name\}/);
		assert.match(read('src/routes/projects/[id]/CatalogCopyRow.svelte'), /subject="\{label\} on \{copy\.host_name\}"\s+drop=\{\[`\$\{copy\.catalog_entry \?\? ''\} on \$\{copy\.host_name\}`, label\]\}/);
		assert.match(read('src/routes/projects/[id]/CatalogIdleRow.svelte'), /subject="\{entry\} on \{host\.name\}"/);
	});
});

describe('dialogs from the bottom, above the keyboard (§3.1)', () => {
	const css = read('src/app.css');
	const block = css.slice(css.indexOf('@media (max-width: 639.98px)'), css.indexOf('@media (hover: none)'));

	test('the phone block anchors every dialog and confirm to the bottom, full width', () => {
		assert.match(
			block,
			/\[data-slot='dialog-content'\],\s*\[data-slot='alert-dialog-content'\] \{\s*top: auto;\s*bottom: var\(--keyboard-inset, 0px\);\s*left: 0;\s*translate: 0 0;\s*width: 100%;\s*max-width: none;/
		);
		assert.match(block, /max-height: min\(85dvh, calc\(100dvh - var\(--keyboard-inset, 0px\) - 1rem\)\);\s*overflow-y: auto;/);
		assert.match(block, /padding-bottom: max\(1rem, env\(safe-area-inset-bottom\)\);/);
	});

	test('watchKeyboard keeps --keyboard-inset at what the keyboard covers', () => {
		const listeners = new Map<string, () => void>();
		const props = new Map<string, string>();
		const view = {
			height: 800,
			offsetTop: 0,
			addEventListener: (name: string, run: () => void) => void listeners.set(name, run),
			removeEventListener: (name: string) => void listeners.delete(name)
		};
		const win = {
			innerHeight: 800,
			visualViewport: view,
			document: { documentElement: { style: { setProperty: (name: string, value: string) => void props.set(name, value) } } }
		} as unknown as Window;
		const stop = watchKeyboard(win);
		assert.equal(props.get('--keyboard-inset'), '0px');
		view.height = 460;
		listeners.get('resize')?.();
		assert.equal(props.get('--keyboard-inset'), '340px');
		// A pinch zoom never gives a negative inset.
		view.height = 900;
		listeners.get('scroll')?.();
		assert.equal(props.get('--keyboard-inset'), '0px');
		stop();
		assert.equal(listeners.size, 0);
		assert.doesNotThrow(() => watchKeyboard({ visualViewport: null } as unknown as Window)());
		assert.match(read('src/routes/+layout.svelte'), /onMount\(\(\) => watchKeyboard\(\)\);/);
	});
});

describe('nothing depends on hover (rule 8)', () => {
	test('a screen that cannot hover shows no tooltip, at any width', () => {
		const css = read('src/app.css');
		assert.match(css, /@media \(hover: none\) \{\s*\[data-slot='tooltip-content'\] \{\s*display: none;\s*\}\s*\}/);
	});

	test('cut text is a button: a tap shows it in full', () => {
		const html = render(CutText, { props: { value: '/usr/bin/caddy reload --config /etc/caddy/Caddyfile', class: 'font-mono' } }).body;
		assert.match(html, /<button[^>]*type="button"/);
		assert.match(html, /data-cut-text/);
		assert.match(html, /class="[^"]*\btruncate\b[^"]*font-mono"/);
		assert.match(html, /aria-expanded="false"/);
		assert.match(html, /title="\/usr\/bin\/caddy reload --config \/etc\/caddy\/Caddyfile"/);
		const source = read('src/lib/components/CutText.svelte');
		assert.match(source, /open \? 'break-words whitespace-normal \[overflow-wrap:anywhere\]' : 'truncate'/);
		assert.match(source, /onclick=\{\(\) => \(open = !open\)\}/);
		// It keeps the line's height: the 44 px rule leaves it out.
		assert.match(read('src/app.css'), /button:not\(\[role='switch'\], \[role='checkbox'\], \[data-cut-text\]\)/);
		assert.match(read('src/lib/components/CommandText.svelte'), /<CutText \{\.\.\.props\} value=\{text\} class="max-w-64 font-mono" \/>/);
	});
});
