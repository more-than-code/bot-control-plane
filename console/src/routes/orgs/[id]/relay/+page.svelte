<script lang="ts">
	import { invalidate } from '$app/navigation';
	import { tick } from 'svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SectionNav } from '@more-than-code/product-kit-web/section-nav';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import RefreshButton from '$lib/components/RefreshButton.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import Tabs from '$lib/components/Tabs.svelte';
	import { t } from '$lib/i18n';
	import { orgName } from '$lib/org-name';
	import { orgSubtitle, orgTabs } from '$lib/org-tabs';
	import { RELAY_LABEL, relayChanges, type Relay, type RelayChange } from '$lib/relay-setup';
	import RelayFile from './RelayFile.svelte';
	import RelayForm from './RelayForm.svelte';
	import RemoveRelay from './RemoveRelay.svelte';

	let { data } = $props();

	const setup = $derived(data.setup);
	const relay = $derived(setup?.relay ?? null);
	/** Before the relay is set up the tab has only the form, too few sections for a list. */
	const sections = $derived([
		{ id: 'relay-setup', label: t('relay_setup') },
		{ id: 'relay-hosts', label: t('host_list') },
		...(relay ? [{ id: 'relay-file', label: t('relay_file') }, { id: 'relay-remove', label: t('relay_remove') }] : [])
	]);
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
	<title>{t('ssh_heading')} · Deploybot</title>
</svelte:head>

<PageHeader title={orgName(data.org)} subtitle={orgSubtitle(data.org)}>
	{#snippet actions()}<RefreshButton />{/snippet}
</PageHeader>
<Tabs label={t('org_sections')} current="ssh" items={orgTabs(data.org, { admin: true, ssh: true })} />
<div class="mb-6">
	<h2 class="text-xl font-semibold tracking-tight">{t('relay_title')}</h2>
	<p class="text-muted-foreground max-w-3xl text-sm">{t('relay_about')}</p>
</div>

{#if !setup}
	<Notice tone="error"><MessageText text={data.message ?? ''} /></Notice>
{:else}
	<SectionNav inTab {sections} class="grid max-w-3xl grid-cols-[minmax(0,1fr)] gap-8">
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
					{#if left.hosts.some((host) => host.host_id !== setup.server_host_id)}<CommandBlock command={setup.scripts.host_remove} label={t('ssh_removal_copy')} ariaLabel={t('ssh_removal')} />{/if}
					{#if left.hosts.some((host) => host.host_id === setup.server_host_id)}
						<p class="text-sm font-medium">{t('relay_own')}</p>
						<CommandBlock command={setup.scripts.own_server_remove} label={t('ssh_removal_copy')} ariaLabel={t('ssh_removal')} />
					{/if}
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
	</SectionNav>
{/if}
