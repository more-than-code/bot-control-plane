<script lang="ts">
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { csrfFetch } from '@more-than-code/product-kit-web';
	import { Chat, ChatSession } from '@more-than-code/product-kit-web/chat';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { CHAT_MAX_LENGTH, CHAT_NOTICE, CHAT_PATH, chatLinks, problemText, STARTERS, stopPath, toolText } from '$lib/chat';
	import { count } from '$lib/count';
	import { SIGNUP_URL } from '$lib/site';
	import {
		act, actionText, appStatus, clock, CSRF_HEADER, isBusy, isDeployed, isUp, nextStep, refusalText, VERSION_NAMES,
		type ActionName, type Seat, type Version
	} from '$lib/demo';

	/** The visitor's own seat: what to try next, the buttons, the chat and the live panel. */
	let { seat, chat, secondsLeft, sawRecovery, onchange, onend }: {
		seat: Seat;
		chat: boolean;
		secondsLeft: number;
		sawRecovery: boolean;
		onchange: () => Promise<void>;
		onend: () => Promise<void>;
	} = $props();

	let sending = $state(false);
	let problem = $state('');
	let log = $state<HTMLElement>();

	// The server keeps the conversation with the visit, so a turn carries only the new message.
	const send = csrfFetch(CSRF_HEADER);
	const session = new ChatSession({
		url: CHAT_PATH,
		stopUrl: stopPath,
		fetch: (input, init) => {
			count('demo-chat');
			return send(input, init);
		},
		onend: () => void onchange()
	});

	const status = $derived(appStatus(seat));
	const last = $derived(actionText(seat));
	const step = $derived(nextStep(seat, sawRecovery));
	const lastMinutes = $derived(secondsLeft <= 120);
	const locked = $derived(sending || isBusy(seat));

	async function press(action: ActionName, version?: Version) {
		sending = true;
		problem = '';
		try {
			await act(action, version);
		} catch (error) {
			problem = refusalText(error);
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

<PageHeader title="Your demo">
	{#snippet actions()}
		<span class="text-muted-foreground text-sm tabular-nums" role="timer">{clock(secondsLeft)} left</span>
		<Button variant="outline" onclick={onend}>End demo</Button>
	{/snippet}
</PageHeader>

<!-- Stands in for the countdown strip until Product Kit has it (docs/spec-public-demo.md, Part A). -->
<div aria-live="polite">
	{#if lastMinutes}
		<Notice tone="warning">
			Less than 2 minutes left. Want to keep going?
			<a class="text-primary underline-offset-4 hover:underline" href={SIGNUP_URL} target="_blank" rel="noopener">Create your account</a>.
		</Notice>
	{/if}
</div>

<div class="grid items-start gap-4 lg:grid-cols-2">
	<Card.Root>
		<Card.Header>
			<Card.Title>Try this next</Card.Title>
			<Card.Description>{locked && last ? 'Watch the panel while Deploybot works.' : step.text}</Card.Description>
		</Card.Header>
		<Card.Content class="space-y-5">
			<div class="space-y-2">
				<h3 class="text-sm font-medium">Deploy</h3>
				<div class="flex flex-wrap gap-2">
					{@render button('Version 1', 'deploy', 'v1')}
					{@render button('Version 2', 'deploy', 'v2')}
					{@render button('Broken version', 'deploy', 'broken')}
				</div>
			</div>
			<div class="space-y-2">
				<h3 class="text-sm font-medium">Manage</h3>
				<div class="flex flex-wrap gap-2">
					{@render button('Restart', 'restart', undefined, !isDeployed(seat))}
					{@render button(seat.previous ? `Roll back to ${VERSION_NAMES[seat.previous].toLowerCase()}` : 'Roll back', 'rollback', undefined, !seat.previous)}
					{@render button('Stop', 'stop', undefined, seat.container !== 'running')}
					{@render button('Remove', 'remove', undefined, !isDeployed(seat))}
				</div>
			</div>
			<div aria-live="polite">
				{#if problem}<Notice tone="error" text={problem} />{:else if last}<Notice tone={last.tone} text={last.text} />{/if}
			</div>
		</Card.Content>
	</Card.Root>

	{#if chat}
		<!-- Beside the left column the chat is as tall as that column: the card is out of the grid's flow, so a long
		     conversation scrolls inside it and never stretches the page. -->
		<div class="lg:relative lg:row-span-2 lg:self-stretch">
			<Card.Root class="gap-0 overflow-hidden pb-0 lg:absolute lg:inset-0">
				<Card.Header>
					<Card.Title>Or ask the assistant</Card.Title>
					<Card.Description>It can press the buttons for you.</Card.Description>
				</Card.Header>
				<div class="h-[32rem] max-h-[75dvh] lg:h-auto lg:max-h-none lg:min-h-0 lg:flex-1">
					<Chat
						{session}
						placeholder="Ask, or say what to do"
						notice={CHAT_NOTICE}
						starters={STARTERS}
						maxLength={CHAT_MAX_LENGTH}
						toolLabel={toolText}
						links={chatLinks(seat.address)}
						{problemText}
					/>
				</div>
			</Card.Root>
		</div>
	{/if}

	<Card.Root>
		<Card.Header>
			<Card.Title>On the server</Card.Title>
			<Card.Description>Live, read by Deploybot every few seconds.</Card.Description>
			{#if seat.console}
				<Card.Action>
					<Button variant="outline" size="sm" href={seat.console} target="_blank" data-sveltekit-reload>
						Open in the console<ExternalLink aria-hidden="true" /><span class="sr-only">(opens a new tab)</span>
					</Button>
				</Card.Action>
			{/if}
		</Card.Header>
		<Card.Content class="space-y-4">
			<dl class="grid grid-cols-[auto_1fr] items-center gap-x-6 gap-y-3 text-sm">
				<dt class="text-muted-foreground">App</dt>
				<dd class="flex flex-wrap items-center gap-2">
					<Badge variant="secondary" tone={status.tone}>{status.text}</Badge>
					{#if isDeployed(seat) && seat.version}<span>{VERSION_NAMES[seat.version]}</span>{/if}
				</dd>
				<dt class="text-muted-foreground">Address</dt>
				<dd class="min-w-0">
					{#if isUp(seat)}
						<a class="text-primary inline-flex min-w-0 items-center gap-1.5 break-all underline-offset-4 hover:underline max-sm:min-h-11" href={seat.address} target="_blank" rel="noopener noreferrer">
							{seat.address.replace('https://', '')}<ExternalLink class="size-4 shrink-0" aria-hidden="true" /><span class="sr-only">(opens a new tab)</span>
						</a>
					{:else}
						<span class="text-muted-foreground break-all">{seat.address.replace('https://', '')}</span>
					{/if}
				</dd>
			</dl>
			<div class="space-y-2">
				<h3 class="text-sm font-medium" id="log-title">Log</h3>
				<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
				<pre bind:this={log} class="bg-muted h-52 overflow-auto rounded-lg p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap" tabindex="0" role="region" aria-labelledby="log-title">{seat.lines.length ? seat.lines.join('\n') : 'The app has written nothing yet.'}</pre>
			</div>
		</Card.Content>
	</Card.Root>
</div>
