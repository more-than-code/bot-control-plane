<script lang="ts">
	import { applyAction, postAction } from '$lib/forms';
	import { page } from '$app/state';
	import { onMount, untrack } from 'svelte';
	import { watchKeyboard } from '@more-than-code/product-kit-web';
	import { apiCall } from '$lib/api';
	import { languageKeeper } from '$lib/account-language';
	import AppWindow from '@lucide/svelte/icons/app-window';
	import MessageCircleQuestion from '@lucide/svelte/icons/message-circle-question-mark';
	import MessagesSquare from '@lucide/svelte/icons/messages-square';
	import Mail from '@lucide/svelte/icons/mail';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import LifeBuoy from '@lucide/svelte/icons/life-buoy';
	import CircleUser from '@lucide/svelte/icons/circle-user';
	import LogIn from '@lucide/svelte/icons/log-in';
	import Inbox from '@lucide/svelte/icons/inbox';
	import ServerCog from '@lucide/svelte/icons/server-cog';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import UsersIcon from '@lucide/svelte/icons/users';
	import { AccountMenu, type AccountLink } from '@more-than-code/product-kit-web/account-menu';
	import { AppFooter } from '@more-than-code/product-kit-web/app-footer';
	import { AppShell } from '@more-than-code/product-kit-web/app-shell';
	import { Toaster } from '@more-than-code/product-kit-web/sonner';
	import { createTheme, ThemeSwitch } from '@more-than-code/product-kit-web/theme';
	import AssistantIcon from '$lib/components/AssistantIcon.svelte';
	import DemoStrip from '$lib/components/DemoStrip.svelte';
	import HeaderNav from '$lib/components/HeaderNav.svelte';
	import DesktopNotifySwitch from '$lib/components/DesktopNotifySwitch.svelte';
	import { browserPrefs } from '$lib/desktop-notify';
	import PasskeyGate from '$lib/components/PasskeyGate.svelte';
	import NotificationsBell from '$lib/components/NotificationsBell.svelte';
	import { assistant } from '$lib/assistant.svelte';
	import { demoChat } from '$lib/demo-chat.svelte';
	import { HELP_PAGE, openHelp } from '$lib/help';
	import { i18n, t } from '$lib/i18n';
	import { isBareRoute } from '$lib/bare-route';
	import { adoptLegacyTheme, THEME_KEY } from '$lib/legacy-theme';
	import { browserTimeZone, provideTimeZone, rememberTimeZone } from '$lib/time-zone';
	import { cn } from '$lib/utils';
	import { forgetTab } from '$lib/switch-account';
	import { SITE_URL, SUPPORT_EMAIL } from '$lib/site-url';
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

	/** Signed in with an account; the public demo's visitor ($lib/demo) has none. */
	const hasAccount = $derived(data.user != null && !data.demo);

	// The emails to this person come in the console's language (docs/spec-email-language.md).
	const keepLanguage = languageKeeper((language) => apiCall(fetch, '/v1/me/language', { method: 'PUT', body: { language } }));
	// The demo's visitor has no account to save it on.
	$effect(() => keepLanguage(hasAccount, data.language ?? null, i18n.locale));

	$effect.pre(() => assistant.forAccount(data.assistant ? (data.user?.id ?? null) : null, data.assistantActions, (data.projects ?? []).length > 0));

	/** Sign out from the account menu: the same client action as the `/signout` form, then sign-in. */
	async function signOut() {
		forgetTab();
		await applyAction(await postAction('/signout', new FormData()));
	}

	const accountLinks: AccountLink[] = $derived([
		{ href: '/account/profile', label: t('shell_profile'), icon: CircleUser },
		{ href: '/account/sign-in', label: t('shell_sign_in_methods'), icon: LogIn },
		{ href: '/account/passkeys', label: t('shell_passkeys'), icon: KeyRound },
		// Hidden where the server sends no emails; the page then says so.
		...(data.problemEmails?.available ? [{ href: '/account/emails', label: t('shell_emails'), icon: Mail }] : []),
		{ href: '/account/apps', label: t('shell_connected_apps'), icon: AppWindow },
		{ href: '/requests', label: t('shell_open_requests'), icon: Inbox },
		{ href: HELP_PAGE, label: t('help_title'), icon: LifeBuoy },
		// Only for the account that owns the server; the API refuses everyone else.
		...(data.owner
			? [
					{ href: '/users', label: t('shell_users'), icon: UsersIcon },
					{ href: '/server-settings', label: t('srvset_title'), icon: ServerCog },
					{ href: '/feedback-connection', label: t('fbconn_title'), icon: MessagesSquare },
					{ href: '/visitor-questions', label: t('visitq_title'), icon: MessageCircleQuestion }
				]
			: []),
		...(data.whatsNew
			? [{ href: '/whats-new', label: t('shell_whats_new'), icon: Sparkles, meta: data.whatsNew.version ? `v${data.whatsNew.version}` : undefined }]
			: [])
	]);

	// The host page names its org in its own data; the header's Org ▾ follows it there.
	const pageOrgId = $derived(
		page.route.id === '/hosts/[id]' ? ((page.data as { org?: { id?: string } | null }).org?.id ?? null) : null
	);
	// A page that asks for one decision stands alone, with only the logo (docs/spec-approve-pages.md).
	const bare = $derived(isBareRoute(page.route.id));
	const menus = $derived(hasAccount && !bare);
	const assistantButton = $derived(
		data.demo?.chat
			? { label: t('assist_name'), icon: AssistantIcon, open: demoChat.open, onclick: () => void demoChat.toggle() }
			: hasAccount && data.assistant
				? { label: t('assist_name'), icon: AssistantIcon, open: assistant.open, onclick: () => (assistant.open ? (assistant.open = false) : void openHelp()) }
				: undefined
	);
</script>

<!-- The kit's frame (product-kit web/v0.6.0): Deploybot has no page navigation. Below sm the header is one row that
     sticks to the top (spec-console-phone §3.2); the account menu opens as a bottom sheet there. -->
<AppShell width="wide" {bare} pathname={page.url.pathname} assistant={assistantButton}>
	{#snippet brand()}
		<!-- With the menus, below md the mark stands for the lockup, so the org and project names have room from 640 px. -->
		<svelte:element this={data.demo ? 'span' : 'a'} class={cn('shrink-0 max-sm:flex max-sm:min-h-11 max-sm:items-center', menus && 'max-sm:size-11')} href={data.demo ? undefined : '/projects'} role={data.demo ? 'img' : undefined} aria-label="Deploybot">
			{#if menus}<img src="/brand/favicon.svg" alt="" class="size-7 md:hidden" />{/if}
			<img src="/brand/lockup-light.svg" alt="" class={cn('h-7 w-auto dark:hidden', menus && 'max-md:hidden')} />
			<img src="/brand/lockup-dark.svg" alt="" class={cn('hidden h-7 w-auto dark:block', menus && 'max-md:dark:hidden')} />
		</svelte:element>
	{/snippet}
	{#snippet context()}
		{#if hasAccount}<HeaderNav orgs={data.orgs ?? []} projects={data.projects ?? []} {pageOrgId} />{/if}
	{/snippet}
	{#snippet actions()}
		<!-- Signed out there is no bell or account menu, so the theme switch takes the right edge itself. -->
		{#if hasAccount}
			<NotificationsBell />
		{:else}<ThemeSwitch {theme} />
		{/if}
	{/snippet}
	{#snippet account()}
		{#if data.user && hasAccount}
			<AccountMenu user={{ ...data.user, detail: data.user.email }} links={accountLinks} extra={accountExtra} {theme} {i18n} onsignout={signOut} />
		{/if}
	{/snippet}
	{#snippet footer()}
		<AppFooter
			email={SUPPORT_EMAIL}
			links={[
				{ href: `${SITE_URL}/privacy`, label: t('shell_privacy') },
				{ href: `${SITE_URL}/terms`, label: t('shell_terms') }
			]}
		/>
	{/snippet}
	{#if data.demo}<DemoStrip demo={data.demo} projectIds={(data.projects ?? []).map((project) => project.id)} />{/if}
	{@render children()}
</AppShell>
{#snippet accountExtra(where: 'menu' | 'sheet')}
	<DesktopNotifySwitch {where} />
{/snippet}
{#if hasAccount}<PasskeyGate />{/if}
{#if menus && assistant.session && assistant.Panel}
	{@const Panel = assistant.Panel}
	<Panel />
{:else if data.demo?.chat && demoChat.Panel}
	{@const Panel = demoChat.Panel}
	<Panel />
{/if}
<!-- Success confirmations and problem alerts (spec-console-live-updates §0). Form errors stay inline next to what failed. -->
<Toaster position="bottom-center" />
