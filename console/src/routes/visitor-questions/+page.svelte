<script lang="ts">
	import { invalidate } from '$app/navigation';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { ErrorState } from '@more-than-code/product-kit-web/state';
	import { accountTrail } from '$lib/account-trail';
	import { failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatDay, formatUtcDay } from '$lib/format';
	import { messageText, t } from '$lib/i18n';
	import { preparePrompt } from '$lib/passkey';
	import { confirmStep } from '$lib/passkey-gate';
	import { timeZoneSource } from '$lib/time-zone';
	import { deleteAll, type WeekSummary as Week } from '$lib/visitor-questions';
	import KeptChats from './KeptChats.svelte';
	import WeekSummary from './WeekSummary.svelte';

	// What visitors ask (docs/spec-visitor-questions.md). Only for the server's owner.
	let { data } = $props();

	const zone = timeZoneSource();
	const again = () => invalidate('app:visitor-questions');

	/** Goes down by one with a chat deleted below, until the next read of the page. */
	let count = $derived(data.kept?.key.chats ?? 0);

	let error = $state('');
	let done = $state('');
	let busy = $state(false);

	/** Deletes everything with the answer to its own passkey prompt; closing the prompt changes nothing. */
	async function wipe() {
		if (busy) return;
		busy = true;
		error = done = '';
		try {
			const credential = await confirmStep({
				title: t('visitq_delete_all_title'),
				message: `${t('visitq_delete_all_message')} ${t('pkgate_message_once')}`,
				confirmLabel: t('visitq_delete_all'),
				destructive: true,
				prepare: () => preparePrompt('delete_visitor_chats')
			});
			if (!credential) return;
			await deleteAll(credential);
			done = t('visitq_deleted_all');
			await again();
		} catch (err) {
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}

	const weekTitle = (row: Week) => t('visitq_week', { week: row.week, from: formatUtcDay(row.from), to: formatUtcDay(row.to) });
</script>

<svelte:head>
	<title>{t('visitq_title')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('visitq_title')} subtitle={t('visitq_about')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('visitq_title') })} />{/snippet}
</PageHeader>
{#if !data.kept}
	<ErrorState message={messageText(data.message ?? '')} onretry={again} />
{:else}
	{@const { key, summaries, first } = data.kept}
	<div class="grid max-w-3xl min-w-0 gap-8">
		{#if error}<Notice tone="error"><MessageText text={error} /></Notice>{/if}
		<div role="status" class="empty:hidden">{#if done}<Notice tone="success" text={done} />{/if}</div>
		<Card.Root>
			<Card.Header>
				<Card.Title><h2 class="flex flex-wrap items-center gap-2">{t('visitq_keeping')} <Badge tone={key.madeAt ? 'success' : 'neutral'}>{t(key.madeAt ? 'common_on' : 'common_off')}</Badge></h2></Card.Title>
				<Card.Description>{t(key.madeAt ? 'visitq_on_about' : 'visitq_off_about')}</Card.Description>
			</Card.Header>
			<Card.Content class="grid gap-4">
				<p class="text-sm">
					{[
						key.madeAt ? t('visitq_since', { date: formatDay(key.madeAt, zone?.current) }) : '',
						t('visitq_kept', { count }),
						key.lastDay ? t('visitq_last', { date: formatDay(key.lastDay, 'UTC') }) : ''
					].filter(Boolean).join(' · ')}
				</p>
				<div><Button href="/server-settings/visitor-chats#visitor-key" variant="outline" class="max-sm:min-h-11">{t('visitq_to_key')}</Button></div>
			</Card.Content>
		</Card.Root>

		<section class="min-w-0">
			<PageHeader level={2} title={t('visitq_summaries')} subtitle={t('visitq_summaries_about')} />
			{#if summaries.length === 0}
				<p class="text-muted-foreground text-sm">{t('visitq_no_summary')}</p>
			{:else}
				<div class="border-border divide-border divide-y rounded-lg border">
					{#each summaries as row, index (row.from)}
						<details class="min-w-0 px-4" open={index === 0}>
							<summary class="cursor-pointer py-3 text-sm font-medium"><h3 class="inline">{weekTitle(row)}</h3></summary>
							<div class="pb-4"><WeekSummary result={row.result} /></div>
						</details>
					{/each}
				</div>
			{/if}
		</section>

		<section class="min-w-0">
			<PageHeader level={2} title={t('visitq_chats_title')} subtitle={t('visitq_chats_about')}>
				{#snippet actions()}
					{#if count > 0 || summaries.length > 0}<Button variant="outline" disabled={busy} onclick={() => void wipe()}>{t('visitq_delete_all')}</Button>{/if}
				{/snippet}
			</PageHeader>
			<!-- A new read of the page starts the list again; one deleted chat only changes the numbers above. -->
			{#key first}<KeptChats {first} ondeleted={() => (count = Math.max(0, count - 1))} />{/key}
		</section>
	</div>
{/if}
