<script lang="ts">
	import { invalidate } from '$app/navigation';
	import { tick } from 'svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { t } from '$lib/i18n';
	import { orgInWords } from '$lib/org-name';
	import { RELAY_LABEL, relayChanges, type Relay, type RelayChange } from '$lib/relay-setup';
	import RelayFile from './RelayFile.svelte';
	import RelayForm from './RelayForm.svelte';
	import RemoveRelay from './RemoveRelay.svelte';

	let { data } = $props();

	const setup = $derived(data.setup);
	const relay = $derived(setup?.relay ?? null);
	let saved = $state(false);
	let changes = $state.raw<RelayChange[]>([]);
	/** After a removal: the hosts that go on trusting the key until the block has run there. */
	let left = $state.raw<Relay | null>(null);
	/** Counts the saves: the form then starts again from what is held, with nothing ticked. */
	let round = $state(0);

	async function changed(removed: Relay | null) {
		const before = relay;
		left = removed;
		saved = removed == null;
		await invalidate('org:relay');
		round += 1;
		changes = saved && relay ? relayChanges(before, relay) : [];
		await tick();
		document.getElementById('relay-result')?.focus();
	}
</script>

<svelte:head>
	<title>{t('relay_title')} · Deploybot</title>
</svelte:head>

{#snippet before()}<Breadcrumbs items={[{ label: orgInWords(data.org), href: `/orgs/${data.org.id}` }, { label: t('host_list'), href: `/orgs/${data.org.id}?tab=hosts` }, { label: t('relay_title') }]} />{/snippet}
<PageHeader title={t('relay_title')} subtitle={t('relay_about')} {before} />

{#if !setup}
	<Notice tone="error"><MessageText text={data.message ?? ''} /></Notice>
{:else}
	<div class="grid min-w-0 max-w-3xl grid-cols-[minmax(0,1fr)] gap-8">
		<div class="grid min-w-0 gap-3">
			<div class="flex flex-wrap items-center gap-2" role="status">
				<StatusBadge status={relay?.state === 'awake' ? 'up' : 'stopped'} text={t(relay ? `ssh_relay_${relay.state}` : 'ssh_access_not_set_up')} />
				{#if relay?.last_seen_at}<span class="text-muted-foreground text-sm">{t('relay_last_seen')} <LocalTime iso={relay.last_seen_at} /></span>{/if}
				{#if relay?.url}<a class="text-sm underline underline-offset-3" href={relay.url} target="_blank" rel="noreferrer">{t('ssh_asleep_link')}</a>{/if}
			</div>
			{#if relay?.state === 'asleep'}<p class="text-muted-foreground text-sm">{t('relay_asleep_about')}</p>{/if}
			<div id="relay-result" tabindex="-1" class="grid min-w-0 gap-3 outline-none" role="status">
				{#if saved}<Notice tone="info">{t('relay_saved')}{#if changes.length > 0}{' '}{t('relay_changes', { changes: changes.map(({ kind, name, field }) => t(`relay_change_${kind}`, { name: field ? t(RELAY_LABEL[field]) : name })).join(t('who_ssh_comma')) })}{/if}</Notice>{/if}
				{#if left}
					<Notice tone="warning">{t('relay_removed', { hosts: left.hosts.map((host) => host.name).join(t('who_ssh_comma')) })}</Notice>
					<CommandBlock command={setup.scripts.host_remove} label={t('ssh_removal_copy')} ariaLabel={t('ssh_removal')} />
				{/if}
			</div>
		</div>

		{#key round}
			<RelayForm orgId={data.org.id} {setup} hosts={data.hosts} onsaved={() => changed(null)} />
		{/key}
		{#if relay}
			<RelayFile {relay} {setup} />
			<RemoveRelay {relay} onremoved={() => changed(relay)} />
		{/if}
	</div>
{/if}
