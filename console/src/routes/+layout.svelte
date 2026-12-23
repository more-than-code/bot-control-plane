<script lang="ts">
	import { applyAction, postAction } from '$lib/forms';
	import { clearOpenStorage, visitStorage } from '$lib/catalog-open';
	import { page } from '$app/state';
	import { onMount, untrack } from 'svelte';
	import { watchKeyboard } from '@more-than-code/product-kit-web';
	import AppWindow from '@lucide/svelte/icons/app-window';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import Inbox from '@lucide/svelte/icons/inbox';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import { AccountMenu, type AccountLink } from '@more-than-code/product-kit-web/account-menu';
	import { AppShell } from '@more-than-code/product-kit-web/app-shell';
	import { Toaster } from '@more-than-code/product-kit-web/sonner';
	import { createTheme, ThemeSwitch } from '@more-than-code/product-kit-web/theme';
	import HeaderNav from '$lib/components/HeaderNav.svelte';
	import DesktopNotifySwitch from '$lib/components/DesktopNotifySwitch.svelte';
	import { browserPrefs } from '$lib/desktop-notify';
	import { signOutCleanup } from '$lib/problem-alerts';
	import NotificationsBell from '$lib/components/NotificationsBell.svelte';
	import { i18n, t } from '$lib/i18n';
	import { adoptLegacyTheme, THEME_KEY } from '$lib/legacy-theme';
	import { browserTimeZone, provideTimeZone, rememberTimeZone } from '$lib/time-zone';
	import { cn } from '$lib/utils';
	import { SITE_URL } from '$lib/site-url';
	import '../app.css';

	let { children, data } = $props();

	// The kit's theme (product-kit web/v0.5.0), saved in the browser; a choice saved in the old cookie moves over once.
	adoptLegacyTheme(browserPrefs(), typeof document === 'undefined' ? null : document);
	const theme = createTheme({ key: THEME_KEY });

	// The saved zone from the layout load. After mount the browser replaces it
	// when the viewer is in a different zone.
	let timeZone = $state(untrack(() => data.timeZone));
	provideTimeZone({
		get current() {
			return timeZone;
		}
	});

	onMount(() => {
		const local = browserTimeZone();
		if (!local || local === timeZone) return;
		timeZone = local;
		rememberTimeZone(local);
	});

	// A dialog anchored to the bottom of a phone screen stays above the on-screen keyboard.
	onMount(() => watchKeyboard());

	/** Signing out also forgets which catalog entries were open in this tab, its alert keys and the desktop notifications choice. */
	function forgetTab() {
		clearOpenStorage(visitStorage());
		signOutCleanup(visitStorage(), browserPrefs());
	}

	/** Sign out from the account menu: the same client action as the `/signout` form, then sign-in. */
	async function signOut() {
		forgetTab();
		await applyAction(await postAction('/signout', new FormData()));
	}

	const accountLinks: AccountLink[] = $derived([
		{ href: '/account/passkeys', label: t('shell_passkeys'), icon: KeyRound },
		{ href: '/account/apps', label: t('shell_connected_apps'), icon: AppWindow },
		{ href: '/requests', label: t('shell_open_requests'), icon: Inbox },
		...(data.whatsNew
			? [{ href: '/whats-new', label: t('shell_whats_new'), icon: Sparkles, meta: data.whatsNew.version ? `v${data.whatsNew.version}` : undefined }]
			: [])
	]);

	// Same link style as the sign-in line.
	const footerLink =
		'rounded-sm underline underline-offset-4 max-sm:inline-flex max-sm:min-h-11 max-sm:min-w-11 max-sm:items-center max-sm:justify-center hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';
	// The host page names its org in its own data; the header's Org ▾ follows it there.
	const pageOrgId = $derived(
		page.route.id === '/hosts/[id]' ? ((page.data as { org?: { id?: string } | null }).org?.id ?? null) : null
	);
</script>

<!-- The kit's frame (product-kit web/v0.6.0): Deploybot has no page navigation. Below sm the header is one row that
     sticks to the top (spec-console-phone §3.2); the account menu opens as a bottom sheet there. -->
<AppShell width="wide" pathname={page.url.pathname}>
	{#snippet brand()}
		<!-- Signed in, below md the mark stands for the lockup, so the org and project names have room from 640 px. -->
		<a class={cn('shrink-0', data.user && 'max-sm:flex max-sm:size-11 max-sm:items-center')} href="/projects" aria-label="Deploybot">
			{#if data.user}<img src="/brand/favicon.svg" alt="" class="size-7 md:hidden" />{/if}
			<img src="/brand/lockup-light.svg" alt="" class={cn('h-6 w-auto dark:hidden', data.user && 'max-md:hidden')} />
			<img src="/brand/lockup-dark.svg" alt="" class={cn('hidden h-6 w-auto dark:block', data.user && 'max-md:dark:hidden')} />
		</a>
	{/snippet}
	{#snippet context()}
		{#if data.user}<HeaderNav orgs={data.orgs ?? []} projects={data.projects ?? []} {pageOrgId} />{/if}
	{/snippet}
	{#snippet actions()}
		<!-- Signed out there is no bell or account menu, so the theme switch takes the right edge itself. -->
		{#if data.user}<NotificationsBell />{:else}<ThemeSwitch {theme} />{/if}
	{/snippet}
	{#snippet account()}
		{#if data.user}
			<AccountMenu user={data.user} links={accountLinks} extra={accountExtra} {theme} {i18n} onsignout={signOut} />
		{/if}
	{/snippet}
	{#snippet footer()}
		<nav class="flex flex-wrap gap-x-4 gap-y-1" aria-label={t('shell_legal')}>
			<a class={footerLink} href="{SITE_URL}/privacy">{t('shell_privacy')}</a>
			<a class={footerLink} href="{SITE_URL}/terms">{t('shell_terms')}</a>
		</nav>
	{/snippet}
	{@render children()}
</AppShell>
{#snippet accountExtra(where: 'menu' | 'sheet')}
	<DesktopNotifySwitch {where} />
{/snippet}
<!-- Success confirmations and problem alerts (spec-console-live-updates §0). Form errors stay inline next to what failed. -->
<Toaster position="bottom-center" />
