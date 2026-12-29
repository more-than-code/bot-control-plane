<script lang="ts">
	import { onMount } from 'svelte';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { csrfFetch } from '@more-than-code/product-kit-web';
	import { Chat, ChatSession } from '@more-than-code/product-kit-web/chat';
	import * as Card from '@more-than-code/product-kit-web/card';
	import * as Collapsible from '@more-than-code/product-kit-web/collapsible';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { CHAT_MAX_LENGTH, CHAT_PATH, chatLinks, problemKey, STARTERS, stopPath, toolKey } from '$lib/chat';
	import { count } from '$lib/count';
	import { aroundLink, i18n, t, type TextKey } from '$lib/i18n';
	import { serverPlace, serverRows } from '$lib/server';
	import { SIGNUP_URL } from '$lib/site';
	import {
		act, actionText, appStatus, clock, CSRF_HEADER, isBusy, isDeployed, isUp, nextStep, refusalKey,
		type ActionName, type Host, type Seat, type Version
	} from '$lib/demo';

	/** The visitor's own seat: what to try next, the buttons, the chat, and the live panel with the server it all runs on. */
	let { seat, host, chat, secondsLeft, sawRecovery, onchange, onend }: {
		seat: Seat;
		host: Host | null;
		chat: boolean;
		secondsLeft: number;
		sawRecovery: boolean;
		onchange: () => Promise<void>;
		onend: () => Promise<void>;
	} = $props();

	let sending = $state(false);
	let problem = $state<TextKey | null>(null);
	let log = $state<HTMLElement>();

	// The server keeps the conversation with the visit, so a turn carries only the new message.
	const send = csrfFetch(CSRF_HEADER);
	const session = new ChatSession({
		url: CHAT_PATH,
		stopUrl: stopPath,
		fetch: (input, init) => {
			if (input === CHAT_PATH) count('demo-chat');
			return send(input, init);
		},
		onend: () => void onchange()
	});
	onMount(() => {
		if (chat) void session.load();
	});

	let serverOpen = $state(false);
	const status = $derived(appStatus(seat));
	const last = $derived(actionText(seat, t));
	const step = $derived(nextStep(seat, sawRecovery));
	const lastMinutesText = $derived(aroundLink('seat_last_minutes'));
	const lastMinutes = $derived(secondsLeft <= 120);
	const locked = $derived(sending || isBusy(seat));

	async function press(action: ActionName, version?: Version) {
		sending = true;
		problem = null;
		try {
			await act(action, version);
		} catch (error) {
			problem = refusalKey(error);
		}
		await onchange();
		sending = false;
	}

	const suggested = (action: ActionName, version?: Version) => !locked && step.suggest?.action === action && step.suggest.version === version;

	// Keep the newest line in view, also when the log gets lower because the server's row opens.
	$effect(() => {
		void seat.lines;
		if (!log) return;
		const box = log;
		const toEnd = () => void (box.scrollTop = box.scrollHeight);
		toEnd();
		const resized = new ResizeObserver(toEnd);
		resized.observe(box);
		return () => resized.disconnect();
	});
</script>

{#snippet button(label: string, action: ActionName, version?: Version, off = false)}
	<Button variant={suggested(action, version) ? 'default' : 'outline'} disabled={locked || off} onclick={() => press(action, version)}>{label}</Button>
{/snippet}

<PageHeader title={t('seat_title')}>
	{#snippet actions()}
		<span class="text-muted-foreground text-sm tabular-nums" role="timer">{t('seat_left', { time: clock(secondsLeft) })}</span>
		<Button variant="outline" onclick={onend}>{t('seat_end')}</Button>
	{/snippet}
</PageHeader>

<!-- Stands in for the countdown strip until Product Kit has it (docs/spec-public-demo.md, Part A). -->
<div aria-live="polite">
	{#if lastMinutes}
		<Notice tone="warning">
			{lastMinutesText[0]}<a class="text-primary underline-offset-4 hover:underline" href={SIGNUP_URL} target="_blank" rel="noopener">{t('sign_up')}</a>{lastMinutesText[1]}
		</Notice>
	{/if}
</div>

<!-- In two columns on a computer, the cards fill the window and the page does not scroll: 14.5rem is the header, the title
     and the footer, 18.5rem the same with the notice of the last minutes. The chat and the log scroll inside their cards. -->
<div
	class={[
		'grid gap-4 max-lg:items-start lg:grid-cols-2 lg:grid-rows-[auto_1fr]',
		lastMinutes ? 'lg:min-h-[min(40rem,calc(100dvh-18.5rem))]' : 'lg:min-h-[min(40rem,calc(100dvh-14.5rem))]'
	]}
>
	<Card.Root>
		<Card.Header>
			<Card.Title>{t('seat_next')}</Card.Title>
			<Card.Description>{locked && last ? t('seat_watch') : t(step.key)}</Card.Description>
		</Card.Header>
		<Card.Content class="space-y-4">
			<div class="grid gap-x-4 gap-y-2 sm:grid-cols-[4rem_1fr]">
				<h3 class="text-sm font-medium sm:pt-1.5">{t('seat_deploy')}</h3>
				<div class="flex flex-wrap gap-2">
					{@render button(t('version_v1'), 'deploy', 'v1')}
					{@render button(t('version_v2'), 'deploy', 'v2')}
					{@render button(t('seat_deploy_broken'), 'deploy', 'broken')}
				</div>
			</div>
			<div class="grid gap-x-4 gap-y-2 sm:grid-cols-[4rem_1fr]">
				<h3 class="text-sm font-medium sm:pt-1.5">{t('seat_manage')}</h3>
				<div class="flex flex-wrap gap-2">
					{@render button(t('seat_restart'), 'restart', undefined, !isDeployed(seat))}
					{@render button(seat.previous ? t('seat_roll_back_to', { version: t(`inline_${seat.previous}`) }) : t('seat_roll_back'), 'rollback', undefined, !seat.previous)}
					{@render button(t('seat_stop'), 'stop', undefined, seat.container !== 'running')}
					{@render button(t('seat_remove'), 'remove', undefined, !isDeployed(seat))}
				</div>
			</div>
			<div aria-live="polite">
				{#if problem}<Notice tone="error" text={t(problem)} />{:else if last}<Notice tone={last.tone} text={last.text} />{/if}
			</div>
		</Card.Content>
	</Card.Root>

	{#if chat}
		<!-- Beside the left column the chat is as tall as that column, but never taller than the window has room for, and
		     it stays in view: the box to type in is always there. The card is out of the grid's flow, so a long
		     conversation scrolls inside it. -->
		<div class={['lg:sticky lg:top-4 lg:row-span-2 lg:min-h-64', lastMinutes ? 'lg:max-h-[calc(100dvh-13.5rem)]' : 'lg:max-h-[calc(100dvh-9.5rem)]']}>
			<Card.Root class="gap-0 overflow-hidden pb-0 lg:absolute lg:inset-0">
				<Card.Header>
					<Card.Title>{t('chat_title')}</Card.Title>
					<Card.Description>{t('chat_help')}</Card.Description>
				</Card.Header>
				<div class="h-[32rem] max-h-[75dvh] lg:h-auto lg:max-h-none lg:min-h-0 lg:flex-1">
					<Chat
						{session}
						placeholder={t('chat_placeholder')}
						notice={session.keep === 'off' ? `${t('chat_notice')} ${t('chat_notice_deleted')}` : t('chat_notice')}
						keepLate={t('chat_keep_late')}
						starters={STARTERS.map((key) => t(key))}
						maxLength={CHAT_MAX_LENGTH}
						dictation
						toolLabel={(tool) => {
							const key = toolKey(tool);
							return key && t(key);
						}}
						links={chatLinks(seat.address)}
						problemText={(problem) => {
							const key = problemKey(problem);
							return key && t(key);
						}}
					/>
				</div>
			</Card.Root>
		</div>
	{/if}

	<Card.Root>
		<Card.Header>
			<Card.Title>{t('seat_server')}</Card.Title>
			<Card.Description>{t('seat_live')}</Card.Description>
			{#if seat.console}
				<Card.Action>
					<Button variant="outline" size="sm" href={seat.console} target="_blank" data-sveltekit-reload>
						{t('seat_console')}<ExternalLink aria-hidden="true" /><span class="sr-only">{t('new_tab')}</span>
					</Button>
				</Card.Action>
			{/if}
		</Card.Header>
		<Card.Content class="flex-1">
			<dl class={['grid h-full grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm', host ? 'grid-rows-[auto_auto_1fr]' : 'grid-rows-[auto_1fr]']}>
				<dt class="text-muted-foreground py-0.5">{t('seat_app')}</dt>
				<dd class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
					<span class="flex items-center gap-2">
						<Badge variant="secondary" tone={status.tone}>{t(status.key)}</Badge>
						{#if isDeployed(seat) && seat.version}{t(`version_${seat.version}`)}{/if}
					</span>
					{#if isUp(seat)}
						<a class="text-primary inline-flex min-w-0 items-center gap-1.5 break-all underline-offset-4 hover:underline max-sm:min-h-11" href={seat.address} target="_blank" rel="noopener noreferrer">
							{seat.address.replace('https://', '')}<ExternalLink class="size-4 shrink-0" aria-hidden="true" /><span class="sr-only">{t('new_tab')}</span>
						</a>
					{:else}
						<span class="text-muted-foreground break-all">{seat.address.replace('https://', '')}</span>
					{/if}
				</dd>
				{#if host}
					<dt class="text-muted-foreground py-0.5 max-sm:py-3">{t('server_name')}</dt>
					<dd class="min-w-0">
						<Collapsible.Root bind:open={serverOpen}>
							<Collapsible.Trigger class="focus-visible:ring-ring/50 flex w-full items-center gap-2 rounded-md text-left outline-none focus-visible:ring-3 max-sm:min-h-11">
								<Badge variant="secondary" tone={host.online ? 'success' : 'neutral'}>{t(host.online ? 'server_online' : 'server_offline')}</Badge>
								<span class="min-w-0">{serverPlace(host, t, i18n.locale)}</span>
								<ChevronDown class={['text-muted-foreground ml-auto size-4 shrink-0', serverOpen && 'rotate-180']} aria-hidden="true" />
							</Collapsible.Trigger>
							<Collapsible.Content>
								<dl class="grid grid-cols-[auto_1fr] gap-x-4 pt-1">
									{#each serverRows(host, t) as row (row.label)}
										<dt class="text-muted-foreground">{row.label}</dt>
										<dd>{row.value}</dd>
									{/each}
								</dl>
							</Collapsible.Content>
						</Collapsible.Root>
					</dd>
				{/if}
				<dt class="text-muted-foreground max-sm:col-span-2 lg:pt-2" id="log-title">{t('seat_log')}</dt>
				<dd class="max-sm:col-span-2 lg:relative lg:min-h-12">
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<pre bind:this={log} class="bg-muted h-36 overflow-auto lg:absolute lg:inset-0 lg:h-auto rounded-lg p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap" tabindex="0" role="region" aria-labelledby="log-title">{seat.lines.length ? seat.lines.join('\n') : t('seat_log_empty')}</pre>
				</dd>
			</dl>
		</Card.Content>
	</Card.Root>
</div>
