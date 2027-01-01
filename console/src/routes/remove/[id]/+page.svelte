<script lang="ts">
	import { askedMessage, askedText, claimBy } from '$lib/asked-by';
	import { applyAction, enhance } from '$lib/forms';
	import { invalidateAll } from '$app/navigation';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { tick } from 'svelte';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { actImpact, removalEffects } from '$lib/approval-pages';
	import { removalWho, requestOrgName } from '$lib/approval-who';
	import { t } from '$lib/i18n';
	import { blockedText, canTick, hostFacts, REMOVAL_TEXT, removalTitle, resultText, tickedAtLoad } from '$lib/removal-request';
	import { timeZoneSource } from '$lib/time-zone';

	let { data, form } = $props();

	const zones = timeZoneSource();
	const request = $derived(data.request && { ...data.request, org_name: requestOrgName(data, data.request) });
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(askedMessage(data.request, form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message));
	const open = $derived(data.view === 'form' && request != null && !declined);
	const outcome = $derived(declined || data.view === 'form' || data.view === 'error' || data.view === 'approved' ? null : askedText(data.request, REMOVAL_TEXT[data.view]));
	const removed = $derived((request?.items ?? []).filter((item) => item.state === 'done').length);

	// The person's ticks over the defaults. They stay when the page loads again; a host that became blocked is left out.
	let changed = $state<Record<string, boolean>>({});
	const posted = $derived((request?.items ?? []).filter((item) => canTick(item) && (changed[item.id] ?? tickedAtLoad(item))).map((item) => item.id));

	let sending = $state(false);

	/** Shows the answer, then loads the page again, which holds every host's result. */
	const send: SubmitFunction = ({ cancel }) => {
		if (sending) return cancel();
		sending = true;
		return async ({ result }) => {
			await applyAction(result);
			if (result.type === 'success' || (result.type === 'failure' && result.data?.stale)) await invalidateAll();
			sending = false;
			await tick();
			document.getElementById('remove-result')?.focus();
		};
	};
</script>

<svelte:head>
	<title>{t('remove_title')} · Deploybot</title>
</svelte:head>

<PageBody>
	<PageHeader title={request ? removalTitle(request) : t('remove_title')} subtitle={askedText(data.request, 'remove_about')} />
	<div id="remove-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if outcome}
			<Notice tone="info">{outcome}</Notice>
		{/if}
		{#if data.view === 'approved'}
			<Notice tone={removed > 0 ? 'success' : 'info'}>{removed > 0 ? t('remove_removed', { count: removed }) : t('remove_none')}</Notice>
		{/if}
		{#if declined}
			<Notice tone="info">{askedText(data.request, REMOVAL_TEXT.declinedNow)}</Notice>
		{/if}
	</div>

	{#if request && (open || data.view === 'approved')}
		{#if open}
			{@const impact = actImpact('removal')}
			<ApprovalView class="mt-4" {impact}>
				<ApprovalGlance {impact} who={removalWho(data, request)} />
				<ApprovalEffects title={t('appr_does')} effects={removalEffects(posted.length)} />
				<ApprovalMore>
					<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
						<dt class="text-muted-foreground">{t('invite_expires')}</dt>
						<dd><LocalTime iso={request.expires_at} /></dd>
					</dl>
				</ApprovalMore>
				<ApprovalClaim text={request.reason} by={claimBy(request)} />
			</ApprovalView>
		{:else if request.reason !== ''}<ApprovalClaim class="mt-6" text={request.reason} by={claimBy(request)} />{/if}

		<ul class="mt-6 grid" aria-label={t('remove_hosts')}>
			{#each request.items as item (item.id)}
				{@const blocked = open ? blockedText(item) : null}
				{@const result = open ? null : resultText(item)}
				<li class="grid min-w-0 border-b py-2 text-sm">
					{#if open}
						<!-- The whole label row is the tap target: at least 44 px tall on a phone. -->
						<Label class="flex min-h-11 items-center gap-2 font-medium">
							<Checkbox
								checked={posted.includes(item.id)}
								disabled={!canTick(item) || sending}
								aria-describedby="remove-facts-{item.id}"
								onCheckedChange={(value) => (changed[item.id] = value === true)}
							/>
							<span class="min-w-0 leading-snug wrap-anywhere" translate="no">{item.name}</span>
						</Label>
					{:else}
						<p class="py-1 font-medium wrap-anywhere" translate="no">{item.name}</p>
					{/if}
					<div id="remove-facts-{item.id}" class={['text-muted-foreground grid gap-1 pb-1 wrap-anywhere', open && 'pl-6']}>
						{#if blocked}<p class="text-foreground">{blocked}</p>{/if}
						{#if result}
							<p class="text-foreground">{result}</p>
						{:else}
							{#if canTick(item) && !item.now.always_on}<p class="text-foreground">{t('remove_sleeps')}</p>{/if}
							{#each hostFacts(item, zones?.current) as fact (fact)}<p>{fact}</p>{/each}
						{/if}
					</div>
				</li>
			{/each}
		</ul>
	{/if}

	{#if open}
		<div class="mt-6 grid gap-4">
			<div class="flex flex-wrap gap-2">
				<form method="POST" action="?/approve" use:enhance={send}>
					{#each posted as id (id)}
						<Input type="hidden" name="item" value={id} />
					{/each}
					<Button type="submit" variant="destructive" disabled={sending || posted.length === 0}>{t('remove_approve', { count: posted.length })}</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance={send}>
					<Button type="submit" variant="outline" disabled={sending}>{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
