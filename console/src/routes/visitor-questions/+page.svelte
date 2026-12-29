<script lang="ts">
	import { invalidate } from '$app/navigation';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SecretOnce } from '@more-than-code/product-kit-web/secret-once';
	import { ErrorState } from '@more-than-code/product-kit-web/state';
	import { accountTrail } from '$lib/account-trail';
	import { failureMessage } from '$lib/api';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatDay, formatUtcDay } from '$lib/format';
	import { messageText, t, type TextKey } from '$lib/i18n';
	import { preparePrompt, type CredentialJson, type PromptAction } from '$lib/passkey';
	import { confirmStep } from '$lib/passkey-gate';
	import { timeZoneSource } from '$lib/time-zone';
	import { deleteAll, makeKey, removeKey, type WeekSummary as Week } from '$lib/visitor-questions';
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
	/** The new key, here only until the owner has copied it or leaves the page. */
	let newKey = $state('');

	/** Runs a step with the answer to its own passkey prompt; closing the prompt changes nothing. */
	async function withPasskey(action: PromptAction, texts: { title: TextKey; message: TextKey; confirm: TextKey }, run: (credential: CredentialJson) => Promise<unknown>) {
		if (busy) return;
		busy = true;
		error = done = '';
		try {
			const credential = await confirmStep({
				title: t(texts.title),
				message: `${t(texts.message)} ${t('pkgate_message_once')}`,
				confirmLabel: t(texts.confirm),
				destructive: action !== 'make_visitor_key',
				prepare: () => preparePrompt(action)
			});
			if (!credential) return;
			await run(credential);
			await again();
		} catch (err) {
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}

	const make = (replaces: boolean) =>
		withPasskey('make_visitor_key', { title: replaces ? 'visitq_new_key_title' : 'visitq_make_key_title', message: replaces ? 'visitq_new_key_message' : 'visitq_make_key_message', confirm: 'passkey_confirm' }, async (credential) => (newKey = await makeKey(credential)));
	const remove = () =>
		withPasskey('remove_visitor_key', { title: 'visitq_remove_key_title', message: 'visitq_remove_key_message', confirm: 'visitq_remove_key' }, async (credential) => {
			await removeKey(credential);
			newKey = '';
		});
	const wipe = () =>
		withPasskey('delete_visitor_chats', { title: 'visitq_delete_all_title', message: 'visitq_delete_all_message', confirm: 'visitq_delete_all' }, async (credential) => {
			await deleteAll(credential);
			done = t('visitq_deleted_all');
		});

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
				{#if newKey}
					<SecretOnce id="visitor-key" label={t('visitq_key')} value={newKey} note={t('visitq_key_note')} ondismiss={() => (newKey = '')} />
				{/if}
				<div class="flex flex-wrap gap-2">
					{#if key.madeAt}
						<Button variant="outline" disabled={busy} onclick={() => void make(true)}>{t('visitq_new_key')}</Button>
						<Button variant="outline" disabled={busy} onclick={() => void remove()}>{t('visitq_remove_key')}</Button>
					{:else}
						<Button disabled={busy} onclick={() => void make(false)}>{t('visitq_make_key')}</Button>
					{/if}
				</div>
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
