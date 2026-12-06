<script lang="ts">
	import { enhance } from '$lib/forms';
	import { clearOpenStorage, visitStorage } from '$lib/catalog-open';
	import { page } from '$app/state';
	import { onMount, untrack } from 'svelte';
	import { watchKeyboard } from '@more-than-code/product-kit-web';
	import AppWindow from '@lucide/svelte/icons/app-window';
	import Inbox from '@lucide/svelte/icons/inbox';
	import LogOut from '@lucide/svelte/icons/log-out';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as DropdownMenu from '@more-than-code/product-kit-web/dropdown-menu';
	import { Toaster } from '@more-than-code/product-kit-web/sonner';
	import AccountSheet from '$lib/components/AccountSheet.svelte';
	import HeaderNav from '$lib/components/HeaderNav.svelte';
	import DesktopNotifySwitch from '$lib/components/DesktopNotifySwitch.svelte';
	import { browserPrefs } from '$lib/desktop-notify';
	import { signOutCleanup } from '$lib/problem-alerts';
	import NotificationsBell from '$lib/components/NotificationsBell.svelte';
	import ThemeSwitch from '$lib/components/ThemeSwitch.svelte';
	import { avatarInitial } from '$lib/avatar';
	import { browserTimeZone, provideTimeZone, rememberTimeZone } from '$lib/time-zone';
	import { cn } from '$lib/utils';
	import { SITE_URL } from '$lib/site-url';
	import '../app.css';

	let { children, data } = $props();

	// A broken or blocked avatar image falls back to the initial.
	let avatarFailed = $state(false);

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

	// Same link style as the sign-in line.
	const footerLink =
		'rounded-sm underline underline-offset-4 max-sm:inline-flex max-sm:min-h-11 max-sm:min-w-11 max-sm:items-center max-sm:justify-center hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';
	// The host page names its org in its own data; the header's Org ▾ follows it there.
	const pageOrgId = $derived(
		page.route.id === '/hosts/[id]' ? ((page.data as { org?: { id?: string } | null }).org?.id ?? null) : null
	);
</script>

<a
	class="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-background focus:px-3 focus:py-2"
	href="#content">Skip to content</a
>
<div class="mx-auto w-full min-w-0 max-w-6xl px-4">
	<!-- Below sm, signed in (spec-console-phone §3.2): one row that sticks to the top. Logo mark, project switcher,
	     bell, avatar; the account links, the theme and Sign out are in the avatar's sheet. -->
	<header
		data-phone-header={data.user ? 'app' : 'signed-out'}
		class={cn(
			'flex flex-col gap-y-2 py-3 sm:flex-row sm:items-center sm:gap-x-3',
			data.user && 'bg-background max-sm:sticky max-sm:top-0 max-sm:z-30 max-sm:-mx-4 max-sm:border-b max-sm:px-4 max-sm:py-1.5'
		)}
	>
		<div class="flex w-full min-w-0 flex-wrap items-center gap-x-3 gap-y-2 sm:contents">
			<!-- Below sm: logo, project switcher, bell and avatar stay on one row; only the nav shrinks. Below md the
			     logo is the mark and Sign out an icon, so the org and project names have room from 640 px. -->
			<div data-header-main class={cn('flex w-full min-w-0 flex-nowrap items-center gap-x-3 sm:contents', data.user && 'max-sm:gap-x-1')}>
				<a class={cn('shrink-0', data.user && 'max-sm:flex max-sm:size-11 max-sm:items-center')} href="/projects" aria-label="Deploybot">
					{#if data.user}<img src="/brand/favicon.svg" alt="" class="size-7 md:hidden" />{/if}
					<img src="/brand/lockup-light.svg" alt="" class={cn('h-6 w-auto dark:hidden', data.user && 'max-md:hidden')} />
					<img src="/brand/lockup-dark.svg" alt="" class={cn('hidden h-6 w-auto dark:block', data.user && 'max-md:dark:hidden')} />
				</a>
				{#if data.user}
					<HeaderNav orgs={data.orgs ?? []} projects={data.projects ?? []} {pageOrgId} />
					<div class="ml-auto flex shrink-0 items-center sm:order-1">
						<NotificationsBell />
						<AccountSheet
							user={data.user}
							theme={data.theme}
							showWhatsNew={data.whatsNew != null}
							whatsNewVersion={data.whatsNew?.version ?? null}
							onSignOut={forgetTab}
						/>
					</div>
				{/if}
			</div>
			{#if data.user}
				<div class="flex min-w-0 max-w-full items-center gap-2 max-sm:hidden sm:order-2">
					<DropdownMenu.Root>
						<DropdownMenu.Trigger
							class={cn(
								buttonVariants({ variant: 'ghost', size: 'sm' }),
								'max-w-full min-w-0 shrink overflow-hidden'
							)}
						>
							{#if data.user.avatarUrl && !avatarFailed}
								<img
									src={data.user.avatarUrl}
									alt=""
									class="size-6 shrink-0 rounded-full"
									referrerpolicy="no-referrer"
									onerror={() => (avatarFailed = true)}
								/>
							{:else}
								<span
									aria-hidden="true"
									class="flex size-6 shrink-0 items-center justify-center rounded-full bg-muted text-xs font-medium text-muted-foreground"
									>{avatarInitial(data.user.name)}</span
								>
							{/if}
							<span class="min-w-0 truncate">{data.user.name || 'Account'}</span>
						</DropdownMenu.Trigger>
						<!-- The content would otherwise take the trigger's width (a short name), wrapping and clipping the items. -->
						<DropdownMenu.Content align="end" class="w-auto min-w-56 max-w-[calc(100vw-2rem)]">
							<DropdownMenu.Item>
								{#snippet child({ props })}
									<a href="/account/apps" {...props}><AppWindow class="size-4" />Connected apps</a>
								{/snippet}
							</DropdownMenu.Item>
							<DropdownMenu.Item>
								{#snippet child({ props })}
									<a href="/requests" {...props}><Inbox class="size-4" />Open requests</a>
								{/snippet}
							</DropdownMenu.Item>
							{#if data.whatsNew}
								<DropdownMenu.Item>
									{#snippet child({ props })}
										<a href="/whats-new" {...props}
											><Sparkles class="size-4" /><span class="min-w-0 truncate">What's new</span>
											{#if data.whatsNew?.version}<span data-whats-new-meta class="text-muted-foreground ml-auto shrink-0 pl-2 font-mono text-xs">v{data.whatsNew.version}</span>{/if}</a
										>
									{/snippet}
								</DropdownMenu.Item>
							{/if}
							<DesktopNotifySwitch />
						</DropdownMenu.Content>
					</DropdownMenu.Root>
					<form class="shrink-0" method="POST" action="/signout" use:enhance onsubmit={forgetTab}>
						<Button type="submit" variant="outline" size="sm"><LogOut class="size-4" /><span class="max-md:sr-only">Sign out</span></Button>
					</form>
				</div>
			{/if}
		</div>
		<!-- Signed out there is no bell, so the theme switch takes the right edge itself. -->
		<div class={cn('sm:order-1', data.user ? 'max-sm:hidden' : 'sm:ml-auto')}>
			<ThemeSwitch value={data.theme} />
		</div>
	</header>
	<main id="content" class={cn('min-w-0 pb-10', data.user && 'max-sm:pt-3')}>
		{@render children()}
	</main>
	<footer class="text-muted-foreground border-t py-4 text-sm">
		<nav class="flex flex-wrap gap-x-4 gap-y-1" aria-label="Legal">
			<a class={footerLink} href="{SITE_URL}/privacy">Privacy</a>
			<a class={footerLink} href="{SITE_URL}/terms">Terms</a>
		</nav>
	</footer>
</div>
<!-- Success confirmations and problem alerts (spec-console-live-updates §0). Form errors stay inline next to what failed. -->
<Toaster position="bottom-center" />
