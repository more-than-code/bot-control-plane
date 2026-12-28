import assert from 'node:assert/strict';
import { test } from 'node:test';
import { render } from 'svelte/server';
import type { Member } from '../src/lib/api-types.ts';
import MembersSection from '../src/routes/projects/[id]/MembersSection.svelte';
import { PROJECT, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';
import { renderCopies } from './copies.ts';

function decode(value: string): string {
	return value.replaceAll('&amp;', '&').replaceAll('&quot;', '"').replaceAll('&#39;', "'");
}

function attr(tag: string, name: string): string | null {
	const found = tag.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`));
	return found ? decode(found[1] ?? '') : null;
}

function textContent(html: string): string {
	return decode(html.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ').trim());
}

/** Accname for a button: aria-labelledby, then aria-label, then the label's text. */
function accessibleName(html: string, id: string): string {
	const button = html.match(new RegExp(`<button\\b(?=[^>]*\\bid="${id}")[^>]*>`));
	assert.ok(button, `missing control ${id}`);
	const tag = button[0];
	const labelledBy = attr(tag, 'aria-labelledby');
	if (labelledBy) {
		return labelledBy
			.split(/\s+/)
			.map((labelId) => {
				const node = html.match(new RegExp(`\\bid="${labelId}"[^>]*>([\\s\\S]*?)</`));
				assert.ok(node, labelId);
				return textContent(node[1] ?? '');
			})
			.join(' ')
			.trim();
	}
	const aria = attr(tag, 'aria-label');
	if (aria) return aria;
	const label = html.match(new RegExp(`<label\\b(?=[^>]*\\bfor="${id}")[^>]*>([\\s\\S]*?)</label>`));
	assert.ok(label, `missing label for ${id}`);
	return textContent(label[1] ?? '');
}

const BEA = '00000000-0000-4000-8000-000000000002';

test('the host filter select is named Host', () => {
	const html = decode(renderCopies({ rows: [], entries: [], hosts: [] }));
	assert.equal(accessibleName(html, 'catalog-host'), 'Host');
});

