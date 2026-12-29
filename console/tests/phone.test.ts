import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { afterEach, describe, test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import type { Notification } from '../src/lib/api-types.ts';
import NotificationsBell from '../src/lib/components/NotificationsBell.svelte';
import { forcePhone, phone, SHEET_ROW } from '@more-than-code/product-kit-web';
import Tabs from '../src/lib/components/Tabs.svelte';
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
		// The query itself is the kit's (product-kit-web phone), tested there.
		assert.equal(phone.current, false);
		forcePhone(true);
		assert.equal(phone.current, true);
		forcePhone(null);
		assert.equal(phone.current, false);
		// The stylesheet's phone block uses the same width.
		assert.match(read('src/app.css'), /@media \(max-width: 639\.98px\) \{/);
	});

	test('no component asks the screen width by itself', () => {
		for (const file of ['HeaderNav', 'NotificationsBell', 'DesktopNotifySwitch', 'Tabs']) {
			const source = read(`src/lib/components/${file}.svelte`);
			assert.doesNotMatch(source, /matchMedia|MediaQuery|innerWidth/, file);
		}
	});
});

describe('bottom sheet (§3.1)', () => {
	// The sheet itself is the kit's BottomSheet (product-kit-web bottom-sheet), tested there.

	test('a sheet row is at least 48 px high and its text may wrap', () => {
		// `!`: a row that is a button would otherwise take the 44 px button rule of the phone block.
		assert.ok(SHEET_ROW.split(' ').includes('min-h-12!'));
		assert.equal(/truncate|whitespace-nowrap/.test(SHEET_ROW), false);
	});

	test('the bell opens a sheet on a phone and the popover on a wide screen, with the same name and dot', () => {
		const initial = { list: { items: [ITEM], unread: 1 }, failed: false };
		const wide = render(NotificationsBell, { props: { initial } }).body;
		// The kit names its trigger data-slot="notifications-bell" in both; the popover's carries data-popover-trigger.
		assert.match(wide, /data-popover-trigger/);
		forcePhone(true);
		const small = render(NotificationsBell, { props: { initial } }).body;
		assert.match(small, /data-slot="notifications-bell"/);
		assert.doesNotMatch(small, /data-popover-trigger/);
		for (const html of [wide, small]) {
			assert.match(html, /aria-label="Notifications, 1 unread"/);
			assert.equal(html.includes('data-bell-dot'), true);
		}
		assert.match(small, /<button[^>]*class="[^"]*\bsize-11\b[^"]*"[^>]*aria-label="Notifications, 1 unread"|<button[^>]*aria-label="Notifications, 1 unread"[^>]*class="[^"]*\bsize-11\b/);
		// The sheet and popover are the kit's NotificationsBell (product-kit web/notifications-bell), tested there.
		assert.match(read('src/lib/components/NotificationsBell.svelte'), /<KitBell\b/);
	});

	test("the account sheet is the kit's AccountMenu: the links, desktop notifications as its extra row, theme, sign out", () => {
		const layout = read('src/routes/+layout.svelte');
		const order = ["href: '/account/profile'", "href: '/account/sign-in'", "href: '/account/passkeys'", "href: '/account/emails'", "href: '/account/apps'", "href: '/requests'", 'href: HELP_PAGE', "...(data.owner", "href: '/users'", "href: '/server-settings'", "href: '/feedback-connection'", "href: '/visitor-questions'", "href: '/whats-new'", '<AccountMenu', '<DesktopNotifySwitch {where} />'].map((text) =>
			layout.indexOf(text)
		);
		assert.ok(order.every((index) => index > 0), JSON.stringify(order));
		assert.deepEqual([...order].sort((a, b) => a - b), order);
		assert.match(layout, /extra=\{accountExtra\} \{theme\} \{i18n\} onsignout=\{signOut\}/);
		// In the sheet the desktop row is a 48 px sheet row with a switch, after a rule.
		const row = read('src/lib/components/DesktopNotifySwitch.svelte');
		assert.match(row, /\{:else if view\.shown\}\s*<div class=\{SHEET_RULE\}><\/div>[\s\S]*<label data-desktop-notify="switch" class=\{SHEET_ROW\}>[\s\S]*<Switch /);
	});
});

describe('one sticky header row (§3.2)', () => {
	const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
	const layout = (user: { id: string; name: string; email: string; avatarUrl: null } | null) => {
		setPageUrl(`http://console.example${user ? '/projects' : '/signin'}`);
		setRouteId(user ? '/projects' : '/signin');
		return render(RootLayout, {
			props: {
				children,
				data: { user, orgs: [], projects: [], timeZone: 'UTC', whatsNew: user ? { version: '0.2.55' } : null }
			}
		}).body;
	};

	test("signed in: the kit's header sticks below sm with the mark; the avatar opens the account sheet there", () => {
		const html = layout({ id: USER.id, name: USER.name, email: USER.email, avatarUrl: null });
		const header = /<header class="([^"]*)" data-slot="app-shell-header"/.exec(html)?.[1] ?? '';
		for (const want of ['max-sm:sticky', 'max-sm:top-0', 'max-sm:z-30', 'max-sm:border-b', 'bg-background'])
			assert.ok(header.split(' ').includes(want), `${want} in ${header}`);
		assert.match(html, new RegExp(`<button[^>]*class="[^"]*size-11 shrink-0 sm:hidden"[^>]*aria-label="Account: ${USER.name}"`));
		assert.match(html, /<img src="\/brand\/favicon\.svg" alt="" class="size-7 md:hidden"\/?>/);
		// From sm the account dropdown holds Sign out; there is no separate Sign out button in the header.
		assert.match(html, /<div class="max-sm:hidden" data-slot="account-menu">/);
		assert.equal(html.includes('>Sign out<'), false);
	});

	test('signed out: the lockup and the theme switch, no avatar', () => {
		const html = layout(null);
		assert.equal(html.includes('/brand/favicon.svg" alt="" class="size-7'), false);
		assert.equal(html.includes('aria-label="Account:'), false);
		assert.match(html, /data-slot="theme-switch"/);
	});
});

describe('control sizes and tabs (§3.4, §3.5)', () => {
	test('the stylesheet sets 44 px once for the phone: height for controls, width for icon buttons', () => {
		const css = read('src/app.css');
		const block = css.slice(css.indexOf('@media (max-width: 639.98px)'));
		assert.match(block, /button:not\(\[role='switch'\], \[role='checkbox'\], \[data-slot='radio-group-item'\], \[data-cut-text\]\),[\s\S]*?\{\s*min-height: 2\.75rem;/);
		assert.match(block, /input:not\(\[type='checkbox'\], \[type='radio'\], \[type='hidden'\], \[type='file'\]\)/);
		assert.match(block, /\[class~='size-7'\][\s\S]*?\{\s*min-width: 2\.75rem;/);
		assert.match(block, /\[data-slot='chat-keep'\] button \{\s*min-height: 0;/);
		assert.equal((css.match(/@media \(max-width/g) ?? []).length, 1);
	});

	describe('a page\'s tabs in the kit\'s bottom bar', () => {
		const keys = ['overview', 'processes', 'services', 'check', 'files', 'policy', 'ssh'];
		const bar = (count: number, current: string) => {
			const items = keys.slice(0, count).map((key) => ({ key, label: `The ${key} tab`, short: key, href: `?tab=${key}` }));
			const html = render(Tabs, { props: { items, current, label: 'Host pages' } }).body;
			const at = html.indexOf('data-slot="app-nav-bar"');
			return at < 0 ? null : html.slice(at, html.indexOf('</nav>', at));
		};
		const links = (html: string | null) => [...(html ?? '').matchAll(/<a href="\?tab=(\w+)"/g)].map((match) => match[1]);

		test('up to five tabs all show; past five the first four and More', () => {
			assert.deepEqual(links(bar(5, 'overview')), keys.slice(0, 5));
			assert.doesNotMatch(bar(5, 'overview') ?? '', /More/);
			assert.deepEqual(links(bar(7, 'overview')), keys.slice(0, 4));
			assert.match(bar(7, 'overview') ?? '', /More/);
		});

		test('one tab is current, and More when the page is in its sheet', () => {
			assert.match(bar(7, 'services') ?? '', /<a href="\?tab=services" aria-current="page"/);
			assert.equal((bar(7, 'services') ?? '').match(/aria-current="page"/g)?.length, 1);
			const more = bar(7, 'ssh') ?? '';
			assert.equal(more.match(/aria-current="page"/g)?.length, 1);
			assert.match(more, /<button[^>]*aria-current="page"/);
		});

		test('the short label shows, a single tab has no bar, and the page leaves room for it', () => {
			assert.match(bar(2, 'overview') ?? '', />overview</);
			assert.equal(bar(1, 'overview'), null);
			assert.match(read('src/app.css'), /\[data-slot='app-shell'\]:has\(\[data-slot='app-nav-bar'\]\) \{\s*padding-bottom: calc\(3\.5rem \+ env\(safe-area-inset-bottom\)\);/);
			assert.match(read('src/app.css'), /body:has\(\[data-slot='app-nav-bar'\]\) \[data-sonner-toaster\] \{\s*--mobile-offset-bottom: /);
		});
	});

	test('the wide header fits from 640 px: the org and project names shrink', () => {
		assert.match(read('src/lib/components/HeaderNav.svelte'), /const trigger = cn\(buttonVariants\(\{ variant: 'ghost', size: 'sm' \}\), 'max-w-48 min-w-0 shrink font-normal max-sm:h-11'\);/);
	});
});
