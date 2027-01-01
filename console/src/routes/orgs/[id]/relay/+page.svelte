<script lang="ts">
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import { invalidate } from '$app/navigation';
	import { tick } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SectionNav } from '@more-than-code/product-kit-web/section-nav';
	import { apiCall, failureMessage } from '$lib/api';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import RefreshButton from '$lib/components/RefreshButton.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import Tabs from '$lib/components/Tabs.svelte';
	import { HELP_PAGE } from '$lib/help';
	import { t } from '$lib/i18n';
	import { orgName } from '$lib/org-name';
	import { orgSubtitle, orgTabs } from '$lib/org-tabs';
	import { OWN_PROJECT } from '$lib/relay-guide';
	import { leftDoneBodies, RELAY_LABEL, relayChanges, type LeftHost, type Relay, type RelayChange } from '$lib/relay-setup';
	import { GOOGLE } from '$lib/ssh-access';
	import RelayFile from './RelayFile.svelte';
	import RelayForm from './RelayForm.svelte';
	import RemoveRelay from './RemoveRelay.svelte';
	import SetUpRelay from './SetUpRelay.svelte';

	let { data } = $props();

	const setup = $derived(data.setup);
	const relay = $derived(setup?.relay ?? null);
	/** The guide's script works only in a project that it made. The relay from before it keeps its form. */
	const byHand = $derived(relay != null && !relay.google_project.startsWith(OWN_PROJECT));
	const sections = $derived(
		relay ? [...(setup?.left_hosts.length ? [{ id: 'relay-left', label: t('relay_left_title') }] : []), { id: 'relay-list', label: t('host_list') }, ...(byHand ? [{ id: 'relay-old', label: t('rguide_old') }] : []), { id: 'relay-remove', label: t('relay_remove') }] : []
	);
	const names = (relay: Relay) => relay.hosts.map((host) => host.name).join(t('who_ssh_comma'));
	let saved = $state(false);
	let changes = $state.raw<RelayChange[]>([]);
	/** A save gave the relay another key. The hosts of before trust the old one until a block has run there. */
	const rekeyed = $derived(saved && changes.some((change) => change.field === 'ca_key'));
	/** They go on trusting a key that is not the relay's until the removal block has run there. */
	const leftOut = $derived(setup?.left_hosts ?? []);
	let clearing = $state(false);
	let notCleared = $state('');
	/** The Google project of a relay that was just removed, if the guide made it. */
	let gone = $state<{ project: string } | null>(null);
	/** Counts the saves: the form then starts again from what is held, with nothing ticked. */
	let round = $state(0);

	async function changed(removed: Relay | null) {
		const before = relay;
		gone = removed && { project: removed.google_project.startsWith(OWN_PROJECT) ? removed.google_project : '' };
		saved = removed == null;
		await invalidate('org:relay');
		round += 1;
		changes = saved && relay ? relayChanges(before, relay) : [];
		await tick();
		document.getElementById('relay-result')?.focus();
	}

	/** Only the hosts that are shown: one that left again since stays on the list. */
	async function cleared() {
		clearing = true;
		notCleared = '';
		try {
			for (const body of leftDoneBodies(leftOut)) await apiCall(fetch, `/v1/orgs/${data.org.id}/relay/left-hosts/done`, { method: 'POST', body });
		} catch (err) {
			notCleared = failureMessage(err);
		}
		await invalidate('org:relay');
		clearing = false;
		await tick();
		document.getElementById('relay-result')?.focus();
	}
</script>

<svelte:head>
	<title>{t('ssh_heading')} · Deploybot</title>
</svelte:head>

{#snippet removal(hosts: readonly LeftHost[])}
	{#if setup}
		{#if hosts.some((host) => host.host_id !== setup.server_host_id)}<CommandBlock command={setup.scripts.host_remove} label={t('ssh_removal_copy')} ariaLabel={t('ssh_removal')} />{/if}
		{#if hosts.some((host) => host.host_id === setup.server_host_id)}
			<p class="text-sm font-medium">{t('relay_own')}</p>
			<CommandBlock command={setup.scripts.own_server_remove} label={t('ssh_removal_copy')} ariaLabel={t('ssh_removal')} />
		{/if}
	{/if}
{/snippet}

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
			{#if setup.off}<Notice tone="warning">{t('rguide_off')}</Notice>{:else if relay?.state === 'asleep'}<p class="text-muted-foreground text-sm">{t('relay_asleep_about')}</p>{/if}
			<div id="relay-result" tabindex="-1" class="grid min-w-0 gap-3 outline-none" role="status">
				{#if saved}<Notice tone="info">{t('relay_saved')}{#if changes.length > 0}{' '}{t('relay_changes', { changes: changes.map(({ kind, name, field }) => t(`relay_change_${kind}`, { name: field ? t(RELAY_LABEL[field]) : name })).join(t('who_ssh_comma')) })}{/if}</Notice>{/if}
				{#if rekeyed}<Notice tone="warning">{t('relay_rekeyed')}</Notice>{/if}
				{#if gone}
					<Notice tone="info">{t('relay_removed')}</Notice>
					{#if gone.project}
						<p class="text-sm">{t('rguide_project')} <a class="underline underline-offset-3" href="{GOOGLE}iam-admin/settings?project={encodeURIComponent(gone.project)}" target="_blank" rel="noreferrer">{t('rguide_project_link')}</a></p>
					{/if}
				{/if}
				{#if leftOut.length > 0}
					<section class="grid min-w-0 gap-3" aria-labelledby="relay-left">
						<h3 id="relay-left" class="text-lg font-semibold tracking-tight">{t('relay_left_title')}</h3>
						<Notice tone="warning">{t('relay_left_out')}</Notice>
						<ul class="divide-border divide-y text-sm">
							{#each leftOut as host (host.host_id)}
								<li class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 py-2">
									<span class="min-w-0 font-medium break-words" translate="no">{host.name}</span>
									<span class="text-muted-foreground">{t('relay_left_since')}: <LocalTime iso={host.left_at} /></span>
								</li>
							{/each}
						</ul>
						{@render removal(leftOut)}
						{#if notCleared}<Notice tone="error"><MessageText text={notCleared} /></Notice>{/if}
						<Button type="button" variant="outline" class="justify-self-start max-sm:min-h-11" disabled={clearing} onclick={cleared}>{#if clearing}<LoaderCircle class="size-4 motion-safe:animate-spin" aria-hidden="true" />{/if}{t('relay_left_done')}</Button>
					</section>
				{/if}
			</div>
		</div>

		{#if relay}
			<div class="grid min-w-0 gap-2 text-sm">
				{#if relay.set_by.name || relay.set_by.email}
					<p class="text-muted-foreground break-words">{t('rguide_set_by')} {relay.set_by.name || relay.set_by.email}</p>
				{/if}
				{#if !relay.set_by.owner}
					<Notice tone="warning">{t('rguide_left', { name: relay.set_by.name || relay.set_by.email || t('rguide_left_nobody'), hosts: names(relay) })}</Notice>
					<CommandBlock command={setup.scripts.host_remove} label={t('ssh_removal_copy')} ariaLabel={t('ssh_removal')} />
				{/if}
			</div>
			<section class="grid min-w-0 gap-3" aria-labelledby="relay-list">
				<h3 id="relay-list" class="text-lg font-semibold tracking-tight">{t('host_list')}</h3>
				<ul class="divide-border divide-y text-sm">
					{#each relay.hosts as host (host.host_id)}
						<li class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 py-2">
							<a class="font-medium break-words underline underline-offset-3 max-sm:py-2.5" href="/hosts/{host.host_id}?tab=ssh">{host.name}</a>
							<span class="text-muted-foreground font-mono break-all" translate="no">{host.address}</span>
							{#if host.off_at}<StatusBadge status="stopped" text={t('ssh_access_off')} />{/if}
							<span class="text-muted-foreground">{t('ssh_last_login')}: {#if host.last_login_at}<LocalTime iso={host.last_login_at} />{:else}{t('ssh_never')}{/if}</span>
						</li>
					{/each}
				</ul>
			</section>
		{:else if setup.may_set_up}
			<div class="grid gap-3 text-sm">
				<p>{t('rguide_cloud')} <a class="underline underline-offset-3" href={HELP_PAGE}>{t('rguide_cloud_ask')}</a></p>
				<p class="font-medium">{t('rguide_need')}</p>
				<ul class="list-disc space-y-1 pl-5">
					<li>{t('rguide_need_google')}</li>
					<li>{t('rguide_reach')}</li>
					<li>{t('rguide_need_root')}</li>
					<li>{t('rguide_need_time')}</li>
				</ul>
			</div>
		{/if}
		<!-- One place for both, because the open guide goes on when its relay is saved. -->
		{#if !byHand && setup.may_set_up}<div class="-mt-4"><SetUpRelay orgId={data.org.id} {setup} hosts={data.hosts} asked={data.asked} /></div>{/if}
		{#if relay}
			{#if byHand && data.owner}
				<details class="min-w-0">
					<summary id="relay-old" class="cursor-pointer text-lg font-semibold tracking-tight">{t('rguide_old')}</summary>
					<div class="mt-4 grid min-w-0 gap-8">
						{#key round}
							<RelayForm orgId={data.org.id} {setup} hosts={data.hosts} onsaved={() => changed(null)} />
						{/key}
						<RelayFile {relay} {setup} />
					</div>
				</details>
			{/if}
			<RemoveRelay {relay} onremoved={() => changed(relay)} />
		{/if}
	</SectionNav>
{/if}
