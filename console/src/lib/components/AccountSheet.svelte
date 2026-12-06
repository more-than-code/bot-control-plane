<script lang="ts">
	import AppWindow from '@lucide/svelte/icons/app-window';
	import Bell from '@lucide/svelte/icons/bell';
	import BellOff from '@lucide/svelte/icons/bell-off';
	import Inbox from '@lucide/svelte/icons/inbox';
	import LogOut from '@lucide/svelte/icons/log-out';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import { enhance } from '$lib/forms';
	import { avatarInitial } from '$lib/avatar';
	import { buttonVariants } from '@more-than-code/product-kit-web/button';
	import { Switch } from '@more-than-code/product-kit-web/switch';
	import { BottomSheet as PhoneSheet } from '@more-than-code/product-kit-web/bottom-sheet';
	import ThemeSwitch from '$lib/components/ThemeSwitch.svelte';
	import {
		BLOCKED_TEXT,
		browserNotifications,
		browserPrefs,
		DESKTOP_LABEL,
		readPref,
		switchView,
		toggleDesktop,
		type SwitchView
	} from '$lib/desktop-notify';
	import { phone, SHEET_RULE } from '@more-than-code/product-kit-web';
	import { SHEET_ROW } from '$lib/phone';
	import type { ThemeChoice } from '$lib/theme';
	import { cn } from '$lib/utils';

	/**
	 * The phone header's account sheet, behind the avatar (docs/spec-console-phone.md §3.2): what the wide header
	 * shows as the account menu, the theme switch and the Sign out button. It mounts its content only while open,
	 * so the desktop-notifications state is read at once, as in the account menu.
	 */
	let {
		user,
		theme,
		whatsNewVersion = null,
		showWhatsNew = false,
		onSignOut
	}: {
		user: { name: string; avatarUrl: string | null };
		theme: ThemeChoice;
		showWhatsNew?: boolean;
		whatsNewVersion?: string | null;
		/** Runs as the sign-out form submits (the layout forgets this tab's state). */
		onSignOut: () => void;
	} = $props();

	let open = $state(false);
	// A broken or blocked avatar image falls back to the initial.
	let avatarFailed = $state(false);
	let notify = $state<SwitchView>({ shown: false, checked: false, blocked: false });

	$effect(() => {
		if (open) notify = switchView(browserNotifications(), readPref(browserPrefs()));
	});
	$effect(() => {
		if (!phone.current) open = false;
	});

	async function notifyChanged(next: boolean): Promise<void> {
		notify = await toggleDesktop(browserNotifications(), browserPrefs(), next);
	}

	const name = $derived(user.name || 'Account');
</script>

{#snippet avatar(size: string)}
	{#if user.avatarUrl && !avatarFailed}
		<img
			src={user.avatarUrl}
			alt=""
			class={cn(size, 'shrink-0 rounded-full')}
			referrerpolicy="no-referrer"
			onerror={() => (avatarFailed = true)}
		/>
	{:else}
		<span
			aria-hidden="true"
			class={cn(size, 'bg-muted text-muted-foreground flex shrink-0 items-center justify-center rounded-full text-xs font-medium')}
			>{avatarInitial(user.name)}</span
		>
	{/if}
{/snippet}

<PhoneSheet
	bind:open
	title={name}
	triggerClass={cn(buttonVariants({ variant: 'ghost', size: 'icon' }), 'size-11 shrink-0 sm:hidden')}
	triggerLabel="Account: {name}"
>
	{#snippet trigger()}
		{@render avatar('size-7')}
	{/snippet}
	{#snippet lead()}
		{@render avatar('size-9')}
	{/snippet}
	<a href="/account/apps" class={SHEET_ROW} onclick={() => (open = false)}><AppWindow class="size-5 shrink-0" />Connected apps</a>
	<a href="/requests" class={SHEET_ROW} onclick={() => (open = false)}><Inbox class="size-5 shrink-0" />Open requests</a>
	{#if showWhatsNew}
		<a href="/whats-new" class={SHEET_ROW} onclick={() => (open = false)}
			><Sparkles class="size-5 shrink-0" /><span class="min-w-0">What's new</span>
			{#if whatsNewVersion}<span data-whats-new-meta class="text-muted-foreground ml-auto shrink-0 pl-2 font-mono text-sm">v{whatsNewVersion}</span
				>{/if}</a
		>
	{/if}
	<div class={SHEET_RULE}></div>
	{#if notify.shown}
		{#if notify.blocked}
			<p data-desktop-notify="blocked" class={cn(SHEET_ROW, 'hover:bg-transparent')}>
				<BellOff class="size-5 shrink-0" />
				<span class="grid min-w-0">
					<span>{DESKTOP_LABEL}</span>
					<span class="text-muted-foreground text-sm">{BLOCKED_TEXT}</span>
				</span>
			</p>
		{:else}
			<label data-desktop-notify="switch" class={SHEET_ROW}>
				<Bell class="size-5 shrink-0" />
				<span class="min-w-0 flex-1">{DESKTOP_LABEL}</span>
				<Switch bind:checked={() => notify.checked, (next) => void notifyChanged(next)} />
			</label>
		{/if}
	{/if}
	<div class="flex min-h-12 items-center justify-between gap-3 px-3">
		<span class="text-base">Theme</span>
		<ThemeSwitch value={theme} />
	</div>
	<div class={SHEET_RULE}></div>
	<form method="POST" action="/signout" use:enhance onsubmit={onSignOut}>
		<button type="submit" class={SHEET_ROW}><LogOut class="size-5 shrink-0" />Sign out</button>
	</form>
</PhoneSheet>
