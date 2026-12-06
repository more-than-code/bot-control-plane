import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { afterEach, describe, test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import type { Notification } from '../src/lib/api-types.ts';
import NotificationsBell from '../src/lib/components/NotificationsBell.svelte';
import NotificationsList from '../src/lib/components/NotificationsList.svelte';
import { forcePhone, phone, SHEET_ROW, stripScrollBy } from '../src/lib/phone.ts';
import RootLayout from '../src/routes/+layout.svelte';
import { USER } from './harness.ts';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';

// docs/spec-console-phone.md, PR 1: the bottom sheet, the header row, control sizes and tabs.

const read = (path: string) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

const ITEM: Notification = {
	key: 'release:0.2.55',
	kind: 'release',
	title: 'Deploybot v0.2.55 is out',
	detail: 'Enrol a host without a join token.',
	href: '/whats-new#v0.2.55',
	at: '2026-12-06T00:00:00Z',
	read: false
};

afterEach(() => forcePhone(null));

describe('phone boundary (§3.0)', () => {
	test('one media query, below sm; the server render is the wide layout unless a test forces the phone one', () => {
		const source = read('src/lib/phone.ts');
		assert.match(source, /new MediaQuery\('\(max-width: 639\.98px\)', false\)/);
		assert.equal(phone.current, false);
		forcePhone(true);
		assert.equal(phone.current, true);
		forcePhone(null);
		assert.equal(phone.current, false);
		// The stylesheet's phone block uses the same width.
		assert.match(read('src/app.css'), /@media \(max-width: 639\.98px\) \{/);
	});

	test('no component asks the screen width by itself', () => {
		for (const file of ['HeaderNav', 'NotificationsBell', 'AccountSheet', 'PhoneSheet', 'Tabs']) {
			const source = read(`src/lib/components/${file}.svelte`);
			assert.doesNotMatch(source, /matchMedia|MediaQuery|innerWidth/, file);
		}
	});
});

describe('bottom sheet (§3.1)', () => {
	test('PhoneSheet: from the bottom, at most 85% high, scrolls inside, safe-area padding, a title', () => {
		const source = read('src/lib/components/PhoneSheet.svelte');
		assert.match(source, /<Sheet\.Content\s+side="bottom"\s+data-phone-sheet\s+class="max-h-\[85dvh\] [^"]*pb-\[env\(safe-area-inset-bottom\)\]"/);
		assert.match(source, /<Sheet\.Title [^>]*>\{title\}<\/Sheet\.Title>/);
		assert.match(source, /<div class="flex min-h-0 flex-col overflow-y-auto[^"]*">\s*\{@render children\(\)\}/);
		// The footer stays outside the scrolling part.
		assert.ok(source.indexOf('{@render children()}') < source.indexOf('{@render footer?.()}'));
		assert.match(source, /<Sheet\.Trigger \{\.\.\.triggerProps\} id=\{triggerId\} class=\{triggerClass\} aria-label=\{triggerLabel\}>/);
	});

	test('a sheet row is at least 48 px high and its text may wrap', () => {
		// `!`: a row that is a button would otherwise take the 44 px button rule of the phone block.
		assert.ok(SHEET_ROW.split(' ').includes('min-h-12!'));
		assert.equal(/truncate|whitespace-nowrap/.test(SHEET_ROW), false);
	});

	test('the bell opens a sheet on a phone and the popover on a wide screen, with the same name and dot', () => {
		const initial = { list: { items: [ITEM], unread: 1 }, failed: false };
		const wide = render(NotificationsBell, { props: { initial } }).body;
		assert.match(wide, /data-slot="popover-trigger"/);
		assert.doesNotMatch(wide, /data-slot="sheet-trigger"/);
		forcePhone(true);
		const small = render(NotificationsBell, { props: { initial } }).body;
		assert.match(small, /data-slot="sheet-trigger"/);
		assert.doesNotMatch(small, /data-slot="popover-trigger"/);
		for (const html of [wide, small]) {
			assert.match(html, /aria-label="Notifications, 1 unread"/);
			assert.equal(html.includes('data-bell-dot'), true);
		}
		assert.match(small, /<button[^>]*class="[^"]*\bsize-11\b[^"]*"[^>]*aria-label="Notifications, 1 unread"|<button[^>]*aria-label="Notifications, 1 unread"[^>]*class="[^"]*\bsize-11\b/);
		const source = read('src/lib/components/NotificationsBell.svelte');
		assert.match(source, /\{#if phone\.current\}\s*<PhoneSheet[\s\S]*?title="Notifications"[\s\S]*?actions=\{markAllButton\}[\s\S]*?\{:else\}\s*<Popover\.Root/);
		assert.match(source, /roomy=\{phone\.current\}/);
	});

	test('sheet rows wrap the title and detail to two lines; the popover rows stay one line', () => {
		const roomy = render(NotificationsList, { props: { items: [ITEM], roomy: true } }).body;
		assert.match(roomy, /class="line-clamp-2 text-base font-medium"/);
		assert.match(roomy, /<span class="line-clamp-2"[^>]*>Enrol a host without a join token\.<\/span>/);
		assert.doesNotMatch(roomy, /max-h-96|class="truncate/);
		assert.match(roomy, /class="[^"]*\bmin-h-14\b/);
		const plain = render(NotificationsList, { props: { items: [ITEM] } }).body;
		assert.match(plain, /<ul class="-mx-1 flex max-h-96 flex-col overflow-y-auto">/);
		assert.doesNotMatch(plain, /line-clamp-2|min-h-14/);
	});

	test('the account sheet holds what the wide header shows: links, desktop notifications, theme, sign out', () => {
		const source = read('src/lib/components/AccountSheet.svelte');
		const order = ['href="/account/apps"', 'href="/requests"', 'href="/whats-new"', 'DESKTOP_LABEL', '<ThemeSwitch', 'action="/signout"'].map((text) =>
			source.indexOf(text, source.indexOf('<PhoneSheet'))
		);
		assert.ok(order.every((index) => index > 0), JSON.stringify(order));
		assert.deepEqual([...order].sort((a, b) => a - b), order);
		assert.match(source, /triggerLabel="Account: \{name\}"/);
		assert.match(source, /triggerClass=\{cn\(buttonVariants\(\{ variant: 'ghost', size: 'icon' \}\), 'size-11 shrink-0 sm:hidden'\)\}/);
		assert.doesNotMatch(source, /#[0-9a-fA-F]{3,8}\b|rgb\(|oklch\(/);
	});
});

describe('one sticky header row (§3.2)', () => {
	const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
	const layout = (user: { id: string; name: string; avatarUrl: null } | null) => {
		setPageUrl(`http://console.example${user ? '/projects' : '/signin'}`);
		setRouteId(user ? '/projects' : '/signin');
		return render(RootLayout, {
			props: {
				children,
				data: { user, orgs: [], projects: [], theme: 'system' as const, timeZone: 'UTC', whatsNew: user ? { version: '0.2.55' } : null }
			}
		}).body;
	};

	test('signed in: the header sticks below sm; the wide account block and theme switch hide there; the avatar opens the sheet', () => {
		const html = layout({ id: USER.id, name: USER.name, avatarUrl: null });
		const header = /<header data-phone-header="app" class="([^"]*)"/.exec(html)?.[1] ?? '';
		for (const want of ['max-sm:sticky', 'max-sm:top-0', 'max-sm:z-30', 'max-sm:border-b', 'bg-background'])
			assert.ok(header.split(' ').includes(want), `${want} in ${header}`);
		assert.match(html, new RegExp(`<button[^>]*aria-label="Account: ${USER.name}"`));
		assert.match(html, /<img src="\/brand\/favicon\.svg" alt="" class="size-7 md:hidden"\/?>/);
		// Below md the wide header keeps the mark and shows Sign out as an icon, so the names have room from 640 px.
		assert.match(html, /<span class="max-md:sr-only">Sign out<\/span>/);
		assert.match(html, /<div class="flex min-w-0 max-w-full items-center gap-2 max-sm:hidden sm:order-2">/);
		assert.match(html, /<div class="sm:order-1 max-sm:hidden">/);
	});

	test('signed out: no sticky row, the lockup and the theme switch stay', () => {
		const html = layout(null);
		const header = /<header data-phone-header="signed-out" class="([^"]*)"/.exec(html)?.[1] ?? '';
		assert.equal(header.includes('sticky'), false, header);
		assert.equal(html.includes('/brand/favicon.svg" alt="" class="size-7'), false);
		assert.equal(html.includes('aria-label="Account:'), false);
		assert.match(html, /data-slot="toggle-group"/);
	});
});

describe('control sizes and tabs (§3.4, §3.5)', () => {
	test('the stylesheet sets 44 px once for the phone: height for controls, width for icon buttons', () => {
		const css = read('src/app.css');
		const block = css.slice(css.indexOf('@media (max-width: 639.98px)'));
		assert.match(block, /button:not\(\[role='switch'\], \[role='checkbox'\], \[data-cut-text\]\),[\s\S]*?\{\s*min-height: 2\.75rem;/);
		assert.match(block, /input:not\(\[type='checkbox'\], \[type='radio'\], \[type='hidden'\], \[type='file'\]\)/);
		assert.match(block, /\[class~='size-7'\][\s\S]*?\{\s*min-width: 2\.75rem;/);
		assert.equal((css.match(/@media \(max-width/g) ?? []).length, 1);
	});

	test('tabs stay on one row below sm and scroll sideways; from sm they wrap as before', () => {
		const source = read('src/lib/components/Tabs.svelte');
		const nav = /<nav[\s\S]*?class="([^"]*)"/.exec(source)?.[1] ?? '';
		for (const want of ['flex', 'overflow-x-auto', 'sm:inline-flex', 'sm:flex-wrap']) assert.ok(nav.split(' ').includes(want), `${want} in ${nav}`);
		assert.equal(nav.split(' ').includes('flex-wrap'), false, nav);
		assert.match(source, /class="inline-flex shrink-0 [^"]*whitespace-nowrap max-sm:min-h-11 /);
		// The current tab is scrolled into view when the row opens: only the row moves, never the page.
		assert.doesNotMatch(source, /scrollIntoView\(/);
		assert.match(source, /nav\.scrollLeft \+= stripScrollBy\(nav\.getBoundingClientRect\(\), tab\.getBoundingClientRect\(\)\);/);
		const strip = { left: 16, right: 374 };
		assert.equal(stripScrollBy(strip, { left: 100, right: 200 }), 0);
		assert.equal(stripScrollBy(strip, { left: 330, right: 430 }), 56);
		assert.equal(stripScrollBy(strip, { left: -40, right: 60 }), -56);
	});

	test('the wide header fits from 640 px: the org and project names shrink and the theme labels wait for lg', () => {
		assert.match(read('src/lib/components/HeaderNav.svelte'), /const trigger = cn\(buttonVariants\(\{ variant: 'ghost', size: 'sm' \}\), 'max-w-48 min-w-0 shrink font-normal max-sm:h-11'\);/);
		assert.match(read('src/lib/components/ThemeSwitch.svelte'), /<span class="max-lg:hidden">\{choice\.label\}<\/span>/);
	});
});
