<script lang="ts">
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Stat, StatRow } from '@more-than-code/product-kit-web/stat';
	import { t } from '$lib/i18n';
	import type { AskedItem, SummaryResult } from '$lib/visitor-questions';

	// One week's summary, as plain text: it is made from what strangers wrote (docs/spec-visitor-questions.md D15).
	let { result }: { result: SummaryResult | null } = $props();

	const lists = $derived(
		result
			? [
					{ title: t('visitq_top'), rows: result.top },
					{ title: t('visitq_unanswered'), rows: result.unanswered },
					{ title: t('visitq_refused'), rows: result.refused }
				].filter(({ rows }) => rows.length > 0)
			: []
	);
</script>

{#snippet list(title: string, rows: AskedItem[])}
	<section class="min-w-0">
		<h4 class="mb-1 text-sm font-semibold">{title}</h4>
		<ul class="divide-border divide-y text-sm">
			{#each rows as row, index (index)}
				<li class="flex items-baseline justify-between gap-4 py-2">
					<span class="min-w-0 wrap-anywhere">{row.text}</span>
					<span class="text-muted-foreground shrink-0 text-xs">{t('visitq_chats', { count: row.chats })}</span>
				</li>
			{/each}
		</ul>
	</section>
{/snippet}

{#if !result}
	<p class="text-muted-foreground text-sm">{t('visitq_not_made')}</p>
{:else}
	<div class="grid min-w-0 gap-6">
		<StatRow columns={2}>
			{#each result.counts as row (row.chat)}
				<Stat label={t(`visitq_chat_${row.chat}`)} value={t('visitq_chats', { count: row.chats })} hint={`${t('visitq_questions', { count: row.questions })} · ${t('visitq_before', { count: row.chatsBefore })}`} />
			{/each}
		</StatRow>
		{#if result.sampled || result.dropped > 0}
			<Notice tone="info" text={[result.sampled ? t('visitq_sampled') : '', result.dropped > 0 ? t('visitq_dropped', { count: result.dropped }) : ''].filter(Boolean).join(' ')} />
		{/if}
		{#each lists as { title, rows } (title)}{@render list(title, rows)}{/each}
		{#if result.suggestions.length > 0}
			<section class="min-w-0">
				<h4 class="mb-1 text-sm font-semibold">{t('visitq_suggestions')}</h4>
				<ol class="divide-border divide-y text-sm">
					{#each result.suggestions as row, index (index)}
						<li class="grid gap-1 py-3">
							<p class="font-medium">{index + 1}. {t(row.kind === 'fact' ? 'visitq_fact' : 'visitq_sentence')} <span class="text-muted-foreground text-xs font-normal">{t('visitq_from', { count: row.chats })}</span></p>
							{#if row.kind === 'fact'}
								<p class="wrap-anywhere">{row.text}</p>
							{:else}
								<p class="text-muted-foreground wrap-anywhere">{t('visitq_now', { text: row.old })}</p>
								<p class="wrap-anywhere">{t('visitq_new', { text: row.new })}</p>
							{/if}
						</li>
					{/each}
				</ol>
			</section>
		{/if}
		<p class="text-muted-foreground text-xs">
			{t('visitq_hint')}{#if result.leftOut > 0}{' '}{t('visitq_left_out', { count: result.leftOut })}{/if}
		</p>
	</div>
{/if}
