<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Terminal } from '@more-than-code/product-kit-web/terminal';
	import { invalidate } from '$app/navigation';
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { hostSessionPath } from '$lib/host-session-page';
	import { t } from '$lib/i18n';
	import { SESSION_TONE, sessionBadgeText, sessionStateText, sessionWhy, type SessionPage } from '$lib/ssh-access';
	import { drawOn, TerminalConnection, type TerminalLink, type TerminalSize } from '$lib/terminal-connection';

	/** The terminal that the person types in, over the whole page (docs/spec-ssh-terminal.md). It stays to read after its end. */
	let { session, sessionKey, disabled, message, onend, onrefused }: { session: SessionPage; sessionKey: string; disabled: boolean; message: string; onend: () => void; /** The key is not this terminal's. */ onrefused: () => void } = $props();

	/** From here the time left stands out. */
	const SOON_MS = 5 * 60_000;

	let terminal = $state<Terminal>();
	let link = $state<TerminalLink>('connecting');
	let connection: TerminalConnection | null = null;
	let drawn = () => {};
	let size: TerminalSize | null = null;
	let now = $state(Date.now());

	/** Something typed was lost: the connection sends nothing until the person has seen that. */
	let held = $state(false);

	const open = $derived(session.state === 'open');
	/** The API's clock against this one, so that a clock that is off does not matter. */
	const ahead = $derived.by(() => {
		const at = Date.parse(session.now);
		return at - untrack(() => Date.now());
	});
	const left = $derived(open && session.ends_at ? Math.max(0, Date.parse(session.ends_at) - now - ahead) : null);
	const clock = $derived(left == null ? '' : `${Math.floor(left / 60_000)}:${String(Math.floor(left / 1000) % 60).padStart(2, '0')}`);
	const soon = $derived(left != null && left < SOON_MS);

	function connect() {
		if (!terminal || !size || connection) return;
		const to = terminal;
		const draws = drawOn({ reset: () => to.reset(), write: (bytes, options) => to.write(bytes, options) });
		drawn = draws.drawn;
		connection = new TerminalConnection({
			key: sessionKey,
			open: () => new WebSocket(`${location.origin.replace(/^http/, 'ws')}${hostSessionPath(session.session_id)}/terminal`),
			screen: draws.screen,
			size,
			onlink: (next) => {
				link = next;
				if (next === 'connected') to.focus();
				if (next === 'no_key') onrefused();
				if (next === 'ended') void invalidate('host:session');
			},
			onlost: () => (held = true)
		});
	}

	function resized({ cols: columns, rows }: { cols: number; rows: number }) {
		size = { columns, rows };
		if (connection) connection.resize(size);
		else if (open) connect();
	}

	function type(bytes: Uint8Array) {
		if (!held && !connection?.type(bytes) && link === 'connected') toast.warning(t('term_full'), { id: 'terminal-full' });
	}

	function goOn() {
		held = false;
		connection?.goOn();
		terminal?.focus();
	}

	onMount(() => {
		const timer = setInterval(() => (now = Date.now()), 1000);
		// A phone cuts the connection while the person looks at another app.
		const back = () => document.visibilityState === 'visible' && connection?.retry();
		document.addEventListener('visibilitychange', back);
		return () => {
			clearInterval(timer);
			document.removeEventListener('visibilitychange', back);
			connection?.stop();
		};
	});

	// While it can't connect, the page finds out whether the terminal ended.
	$effect(() => {
		if (!open || link !== 'connecting') return;
		return startHostsRefresh({ doc: document, ms: 3_000, refresh: () => invalidate('host:session') });
	});

	// Ended elsewhere, or at its time: nothing to connect to any more.
	$effect(() => {
		if (!open) connection?.stop();
	});
</script>

<div class="bg-background fixed inset-0 z-40 flex flex-col gap-2 p-2 pb-[max(0.5rem,env(safe-area-inset-bottom))]" data-terminal-page>
	<PageHeader title={t('term_on', { host: session.host_name })} class="mb-0 [&_h1]:text-base">
		{#snippet actions()}
			{#if open}
				<span class={['text-sm tabular-nums', soon ? 'text-warning font-semibold' : 'text-muted-foreground']}>{t('ssh_left', { time: clock })}</span>
				<Button type="button" variant="destructive" size="sm" class="max-sm:h-11" {disabled} onclick={onend}>{t('ssh_end')}</Button>
			{:else}
				<StatusBadge status={SESSION_TONE[session.state]} text={sessionBadgeText(session.state)} />
			{/if}
		{/snippet}
	</PageHeader>
	<div class="grid gap-2 empty:hidden" role="status">
		{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
		{#if !open}
			<Notice tone={session.state === 'failed' ? 'error' : 'info'}>
				{sessionStateText(session.state)} {sessionWhy(session)} <a class="underline underline-offset-3" href="/hosts/{session.host_id}?tab=ssh">{t('term_another')}</a>
			</Notice>
		{:else}
			{#if link === 'connecting'}<Notice tone="info">{t('term_connecting')}</Notice>{/if}
			{#if link === 'elsewhere'}
				<Notice tone="info">
					{t('term_elsewhere')}
					<Button type="button" variant="link" class="h-auto p-0 underline underline-offset-3" onclick={() => connection?.useHere()}>{t('term_use_here')}</Button>
				</Notice>
			{/if}
			{#if held}
				<Notice tone="warning">
					{t('term_lost')}
					<!-- Not before the screen is back: the last line is what to look at. -->
					{#if link === 'connected'}<Button type="button" variant="link" class="h-auto p-0 underline underline-offset-3" onclick={goOn}>{t('term_go_on')}</Button>{/if}
				</Notice>
			{/if}
			{#if soon}<Notice tone="warning">{t('term_soon')}</Notice>{/if}
		{/if}
	</div>
	<Terminal bind:this={terminal} label={t('term_title', { host: session.host_name })} class="min-h-0 flex-1" onType={type} onSize={resized} onDrawn={() => drawn()} />
	{#if open}<p class="text-muted-foreground text-xs">{t('term_passes')}</p>{/if}
</div>
