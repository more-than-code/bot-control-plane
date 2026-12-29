<script lang="ts">
	import { onMount } from 'svelte';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { csrfFetch } from '@more-than-code/product-kit-web';
	import { Chat, ChatSession } from '@more-than-code/product-kit-web/chat';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { HostCard } from '@more-than-code/product-kit-web/host-card';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { CHAT_MAX_LENGTH, CHAT_PATH, chatLinks, problemKey, STARTERS, stopPath, toolKey } from '$lib/chat';
	import { count } from '$lib/count';
	import { aroundLink, i18n, t, type TextKey } from '$lib/i18n';
	import { serverCard } from '$lib/server';
	import { SIGNUP_URL } from '$lib/site';
	import {
		act, actionText, appStatus, clock, CSRF_HEADER, isBusy, isDeployed, isUp, nextStep, refusalKey,
		type ActionName, type Host, type Seat, type Version
	} from '$lib/demo';

	/** The visitor's own seat: what to try next, the buttons, the chat, the live panel and the server it all runs on. */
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

	const server = $derived(host && serverCard(host, t, i18n.locale));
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

	// Keep the newest line in view.
	$effect(() => {
		void seat.lines;
		if (log) log.scrollTop = log.scrollHeight;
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

<!-- On a computer the page is as high as the window: the left column scrolls by itself and the chat beside it stays in
     view with its text box. 14.5rem is the header, the title and the footer; 18.5rem is that and the notice of the last
     minutes. On a phone the cards follow each other, the chat second, and the page scrolls. -->
<div
	class={[
		'grid items-start gap-4 lg:grid-cols-2',
		chat && 'lg:grid-rows-[minmax(0,1fr)] lg:items-stretch',
		chat && (lastMinutes ? 'lg:max-h-[max(23rem,calc(100dvh-18.5rem))]' : 'lg:max-h-[max(23rem,calc(100dvh-14.5rem))]')
	]}
>
	<!-- The padding keeps the cards' outlines and focus rings inside the box that scrolls. -->
	<div class={['contents', chat && 'max-lg:*:not-first:order-1 lg:-m-1 lg:block lg:space-y-4 lg:overflow-y-auto lg:p-1']}>
		<Card.Root>
			<Card.Header>
				<Card.Title>{t('seat_next')}</Card.Title>
				<Card.Description>{locked && last ? t('seat_watch') : t(step.key)}</Card.Description>
			</Card.Header>
			<Card.Content class="space-y-5">
				<div class="space-y-2">
					<h3 class="text-sm font-medium">{t('seat_deploy')}</h3>
					<div class="flex flex-wrap gap-2">
						{@render button(t('version_v1'), 'deploy', 'v1')}
						{@render button(t('version_v2'), 'deploy', 'v2')}
						{@render button(t('seat_deploy_broken'), 'deploy', 'broken')}
					</div>
				</div>
				<div class="space-y-2">
					<h3 class="text-sm font-medium">{t('seat_manage')}</h3>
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
			<Card.Content class="space-y-4">
				<dl class="grid grid-cols-[auto_1fr] items-center gap-x-6 gap-y-3 text-sm">
					<dt class="text-muted-foreground">{t('seat_app')}</dt>
					<dd class="flex flex-wrap items-center gap-2">
						<Badge variant="secondary" tone={status.tone}>{t(status.key)}</Badge>
						{#if isDeployed(seat) && seat.version}<span>{t(`version_${seat.version}`)}</span>{/if}
					</dd>
					<dt class="text-muted-foreground">{t('seat_address')}</dt>
					<dd class="min-w-0">
						{#if isUp(seat)}
							<a class="text-primary inline-flex min-w-0 items-center gap-1.5 break-all underline-offset-4 hover:underline max-sm:min-h-11" href={seat.address} target="_blank" rel="noopener noreferrer">
								{seat.address.replace('https://', '')}<ExternalLink class="size-4 shrink-0" aria-hidden="true" /><span class="sr-only">{t('new_tab')}</span>
							</a>
						{:else}
							<span class="text-muted-foreground break-all">{seat.address.replace('https://', '')}</span>
						{/if}
					</dd>
				</dl>
				<div class="space-y-2">
					<h3 class="text-sm font-medium" id="log-title">{t('seat_log')}</h3>
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<pre bind:this={log} class="bg-muted h-52 overflow-auto rounded-lg p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap" tabindex="0" role="region" aria-labelledby="log-title">{seat.lines.length ? seat.lines.join('\n') : t('seat_log_empty')}</pre>
				</div>
			</Card.Content>
		</Card.Root>

		{#if server}
			<HostCard
				title={t('server_title')}
				provider={server.provider}
				location={server.location}
				region={server.region}
				name={server.name}
				noProvider={server.noProvider}
				sizes={server.sizes}
				facts={server.facts}
				missing={t('server_not_reported')}
			>
				{#snippet status()}<Badge variant="secondary" tone={host?.online ? 'success' : 'neutral'}>{t(host?.online ? 'server_online' : 'server_offline')}</Badge>{/snippet}
			</HostCard>
		{/if}
	</div>

	{#if chat}
		<!-- The card is out of the grid's flow, so a long conversation scrolls inside it and never stretches the page. -->
		<div class="lg:relative">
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
</div>
