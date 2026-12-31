<script lang="ts">
	import { enhance } from '$lib/forms';
	import { tick } from 'svelte';
	import Plug from '@lucide/svelte/icons/plug';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalStory, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { t } from '$lib/i18n';
	import { CONNECT_TEXT, connectedText, replaceNote } from '$lib/connect-request';
	import { actImpact, githubEffects, requestStory } from '$lib/approval-pages';
	import { githubWho } from '$lib/approval-who';
	import type { SetupStatus } from '$lib/setup-story';

	let { data, form } = $props();

	const request = $derived(data.request);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message);
	// A Continue or Decline the API refused for good (used, expired, not found, not configured): the buttons go.
	const closed = $derived(form != null && 'closed' in form && form.closed === true);
	const outcome = $derived.by(() => {
		if (declined || closed) return null;
		if (data.connectedEnded) return { kind: 'info' as const, text: t(CONNECT_TEXT.connectedEnded) };
		switch (data.view) {
			case 'connected':
				return { kind: 'success' as const, text: connectedText(request?.current_login ?? null) };
			case 'declined':
			case 'withdrawn':
			case 'expired':
			case 'missing':
			case 'invalid':
				return { kind: 'info' as const, text: t(CONNECT_TEXT[data.view]) };
			default:
				return null;
		}
	});
	const showButtons = $derived(data.view === 'form' && request != null && !declined && !closed);
	const replaces = $derived(request ? replaceNote(request.current_login) : null);

	const status = $derived<SetupStatus | null>(
		declined ? 'declined' : showButtons ? 'pending' : data.view === 'connected' ? 'approved' : data.view === 'declined' || data.view === 'expired' ? data.view : null
	);
	const story = $derived(status && request ? requestStory(status, t('appr_story_login'), t('appr_story_pull'), request.reason) : null);

	// A decline, a refusal or a failed Continue: move focus to the outcome, so a screen reader hears it.
	const failedMessage = $derived(form != null && 'message' in form && typeof form.message === 'string');
	$effect(() => {
		if (declined || closed || failedMessage) {
			void tick().then(() => document.getElementById('connect-result')?.focus());
		}
	});
</script>

<svelte:head>
	<title>{t('github_connect')} · Deploybot</title>
</svelte:head>

<PageBody width="narrow">
	<PageHeader title={t('github_connect')} subtitle={t('ghreq_about')} />
	<div id="connect-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if data.note && showButtons}
			<Notice tone={data.note.kind}>{t(data.note.text)}</Notice>
		{/if}
		{#if outcome}
			<Notice tone={outcome.kind}>{outcome.text}</Notice>
		{/if}
		{#if declined}
			<Notice tone="info">{t(CONNECT_TEXT.declinedNow)}</Notice>
		{/if}
	</div>

	{#if story && status && !showButtons}<ApprovalStory class="mt-4" {story} {status} />{/if}

	{#if showButtons && request}
		{@const impact = actImpact('github')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={githubWho(data, request)} {story} />
			<ApprovalEffects title={t('appr_does_continue')} effects={githubEffects(request)} />
			{#if replaces}<p class="text-sm break-words">{replaces}</p>{/if}
			<ApprovalMore>
				<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
					<dt class="text-muted-foreground">{t('ready_registry')}</dt>
					<dd class="font-mono break-all">ghcr.io</dd>
					<dt class="text-muted-foreground">{t('invite_expires')}</dt>
					<dd><LocalTime iso={request.expires_at} /></dd>
				</dl>
			</ApprovalMore>
			<ApprovalClaim text={request.reason} />
		</ApprovalView>
		<div class="mt-6 grid gap-4">
			<p class="text-muted-foreground text-sm">{t(CONNECT_TEXT.safety)}</p>
			<div class="flex flex-wrap gap-2">
				<!-- The browser action keeps the return target and redirects to github.com (spec-console-embedded §12 A2). -->
				<form method="POST" action="?/continue" use:enhance>
					<Button type="submit">
						<Plug class="size-4" />
						{t('ghreq_continue')}
					</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance>
					<Button type="submit" variant="outline">{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
