<script lang="ts">
	import { tick } from 'svelte';
	import { ApprovalEffects, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { actImpact, storageEffects } from '$lib/approval-pages';
	import { storageWho } from '$lib/approval-who';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t, type TextKey } from '$lib/i18n';
	import { STORAGE_PARAMS, type StoragePlace } from '$lib/storage-link';
	import BackupStorageForm from '../../orgs/[id]/BackupStorageForm.svelte';

	let { data, form } = $props();

	const saved = $derived(form != null && 'saved' in form && form.saved === true);
	const refusal = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : null);
	const open = $derived(data.view === 'form' && !saved);
	const LABEL = { endpoint: 'bstore_endpoint', region: 'bstore_region', bucket: 'bstore_bucket' } as const satisfies Record<keyof StoragePlace, TextKey>;
	const OUTCOME = { set: 'blink_set', invalid: 'blink_invalid', missing: 'blink_missing', refused: 'blink_refused' } as const satisfies Record<string, TextKey>;
	const outcome = $derived(saved || data.view === 'form' || data.view === 'error' ? null : t(OUTCOME[data.view]));
	// Someone who may not see the settings gets no link to them.
	const settings = $derived(data.org && data.view !== 'refused' ? `/orgs/${data.org.id}?tab=settings#backup-storage` : null);

	$effect(() => {
		if (saved) void tick().then(() => document.getElementById('storage-result')?.focus());
	});
</script>

<svelte:head>
	<title>{t('blink_title')} · Deploybot</title>
</svelte:head>

{#snippet facts(place: StoragePlace, now: StoragePlace | null)}
	<dl class="grid gap-x-4 gap-y-0.5 text-sm max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2" data-storage-place>
		{#each STORAGE_PARAMS as name (name)}
			<dt class="text-muted-foreground">{t(LABEL[name])}</dt>
			<dd class="min-w-0">
				<span class="font-mono break-all" translate="no">{place[name]}</span>
				{#if now && now[name] !== place[name]}
					<span class="block font-medium" data-changed={name}>{t('blink_now')} <span class="font-mono font-normal break-all" translate="no">{now[name]}</span></span>
				{/if}
			</dd>
		{/each}
	</dl>
{/snippet}

<PageBody>
	<PageHeader title={t('blink_title')} subtitle={open ? t('blink_about') : undefined} />
	<div id="storage-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if data.message && !saved}<Notice tone="error"><MessageText text={data.message} /></Notice>{/if}
		{#if saved}<Notice tone="success">{t('bstore_saved')}</Notice>{/if}
		{#if outcome}<Notice tone={data.view === 'set' ? 'success' : 'info'}>{outcome}</Notice>{/if}
	</div>

	{#if open && data.org && data.place}
		{@const impact = actImpact('storage')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={storageWho(data, data.org)} />
			{@render facts(data.place, data.storage)}
			<Notice tone="warning">{t(data.storage ? 'blink_own_replaces' : 'blink_own')}</Notice>
			<ApprovalEffects title={t('appr_does_save')} effects={storageEffects(data.storage != null)} />
		</ApprovalView>
		<div class="mt-6">
			<BackupStorageForm storage={data.storage} place={data.place} orgId={data.org.id} orgName={data.org.name} action="?/save" message={refusal} stepUp={form != null && 'stepUp' in form && form.stepUp === true} />
		</div>
	{:else if data.place && data.view === 'set'}
		<div class="mt-4">{@render facts(data.place, null)}</div>
	{/if}
	{#if settings}
		<p class="mt-4 text-sm"><a class="inline-flex min-h-11 items-center underline underline-offset-3" href={settings}>{t('blink_settings')}</a></p>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
