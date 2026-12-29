<script lang="ts">
	import { page } from '$app/state';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { ChatAction, ChatPanel, type ChatCard, type ChatProblem } from '@more-than-code/product-kit-web/chat';
	import { ReportCard, type ReportDraft } from '@more-than-code/product-kit-web/report-card';
	import { assistant, type ReportCardState } from '$lib/assistant.svelte';
	import { PREPARE_TOOLS } from '$lib/assistant-actions';
	import { pageLink, proposedReport, turnOf } from '$lib/assistant-chats';
	import { ASSISTANT_LINKS, ASSISTANT_MAX_LENGTH, pageLinkText, problemSentence, starters, toolText } from '$lib/assistant-words';
	import { HELP_PAGE } from '$lib/help';
	import { t } from '$lib/i18n';
	import { sendReport } from '$lib/reports';
	import { SUPPORT_EMAIL } from '$lib/site-url';
	import { randomUuid } from '$lib/uuid';

	/** The support agent beside the page (docs/spec-support-agent.md, step 2). The chat is the kit's; here are its words and its cards. */

	/** Below 1024 px the kit's panel lies over the page, so going to a page closes it. */
	function leave() {
		if (!window.matchMedia('(min-width: 1024px)').matches) assistant.open = false;
	}

	/**
	 * A turn's first report is sent under the turn's own id, so a chat that is opened again cannot send it twice.
	 */
	function cardState(card: ChatCard): ReportCardState {
		const known = assistant.reports.get(card.callId);
		if (known) return known;
		const first = card.message.parts.find((part) => part.type === `tool-${card.name}`);
		const own = first && 'toolCallId' in first && first.toolCallId === card.callId;
		return { id: own ? turnOf(card.message) : randomUuid(), status: 'draft' };
	}

	async function send(card: ChatCard, state: ReportCardState, report: ReportDraft) {
		assistant.reports.set(card.callId, { ...state, status: 'sending' });
		assistant.reports.set(card.callId, { ...state, status: await sendReport(state.id, report, page.url.pathname) });
	}
</script>

{#if assistant.session}
	<ChatPanel
		bind:open={assistant.open}
		session={assistant.session}
		title={t('assist_name')}
		placeholder={t('assist_placeholder')}
		notice={t('assist_notice')}
		{intro}
		starters={starters(assistant.topic)}
		maxLength={ASSISTANT_MAX_LENGTH}
		toolLabel={toolText}
		cards={{ propose_report: reportCard, link_page: linkCard, ...Object.fromEntries(PREPARE_TOOLS.map((tool) => [tool, changeCard])) }}
		links={ASSISTANT_LINKS}
		problemText={problemSentence}
		{problemActions}
		onnew={() => void assistant.fresh()}
	/>
{/if}

{#snippet intro()}
	<div class="text-muted-foreground grid gap-2 text-sm">
		<p>{t(assistant.mayChange ? 'assist_intro_change' : 'assist_intro')}</p>
		<p><a class="text-primary underline underline-offset-4" href={HELP_PAGE} onclick={leave}>{t('assist_earlier')}</a></p>
	</div>
{/snippet}

{#snippet problemActions(problem: ChatProblem)}
	{#if problem.kind === 'limit' || problem.kind === 'failed'}
		<Button variant="outline" size="sm" href={HELP_PAGE} onclick={leave}>{t('assist_form')}</Button>
	{/if}
{/snippet}

{#snippet linkCard(card: ChatCard)}
	{@const link = pageLink(card.output)}
	{#if link}
		<Button variant="outline" class="h-auto max-w-full py-2 text-left whitespace-normal" href={link.href} onclick={leave}>{pageLinkText(link)}</Button>
	{/if}
{/snippet}

{#snippet changeCard(card: ChatCard)}
	{#if assistant.actions}<ChatAction actions={assistant.actions} {card} />{/if}
{/snippet}

{#snippet reportCard(card: ChatCard)}
	{@const report = proposedReport(card.output)}
	{@const state = cardState(card)}
	{#if report && state.status === 'dropped'}
		<p class="text-muted-foreground text-sm">{t('assist_report_dropped')}</p>
	{:else if report && state.status !== 'dropped'}
		<ReportCard
			title={t('assist_report')}
			{report}
			status={state.status}
			kindLabel={t('help_kind')}
			defectLabel={t('help_problem')}
			requirementLabel={t('help_idea')}
			titleLabel={t('help_field_title')}
			detailsLabel={t('help_field_details')}
			hint={t('assist_report_hint')}
			sendLabel={t('help_send')}
			sendingLabel={t('help_sending')}
			cancelLabel={t('assist_report_drop')}
			sentText={t('assist_report_sent')}
			failedText={t('help_failed', { email: SUPPORT_EMAIL })}
			limitedText={t('help_limited')}
			onsend={(edited) => void send(card, state, edited)}
			oncancel={() => assistant.reports.set(card.callId, { ...state, status: 'dropped' })}
		/>
	{/if}
{/snippet}
