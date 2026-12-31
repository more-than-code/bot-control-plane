<script lang="ts">
	import Plus from '@lucide/svelte/icons/plus';
	import { onMount, tick, untrack } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import { ApiError, apiCall, failureMessage } from '$lib/api';
	import type { Host } from '$lib/api-types';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { t, type TextKey } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';
	import { hostBlock, RELAY_FIELDS, RELAY_LABEL, relayBody, type HostDraft, type RelayField, type RelaySetup } from '$lib/relay-setup';
	import { relayNeedsFile } from '$lib/ssh-access';

	/** The values from Google and the hosts. Each value is read where it is made; here it is only typed in. */
	let { orgId, setup, hosts, onsaved }: { orgId: string; setup: RelaySetup; hosts: Host[]; onsaved: () => void } = $props();

	const uid = $props.id();
	const relay = untrack(() => setup.relay);
	const HELP: Partial<Record<RelayField, TextKey>> = { server_id: 'relay_server_id_help', key_version: 'relay_key_version_help', ca_key: 'relay_ca_key_help', address: 'relay_address_help' };

	const fields = $state(Object.fromEntries(RELAY_FIELDS.map((field) => [field, relay?.[field] ?? ''])) as Record<RelayField, string>);
	const blank = (): HostDraft => ({ host_id: '', address: '', port: '22', host_key: '', turn_on: false });
	let rows = $state<HostDraft[]>(relay ? relay.hosts.map((host) => ({ host_id: host.host_id, address: host.address, port: String(host.port), host_key: host.host_key, turn_on: false })) : [blank()]);
	/** Off, with a relay that can't turn it on itself: the host's own page does that otherwise. */
	const isOff = (id: string) => relay != null && relayNeedsFile(relay) && relay.hosts.some((host) => host.host_id === id && host.off_at != null);
	const nameOf = (id: string) => hosts.find((host) => host.id === id)?.name ?? relay?.hosts.find((host) => host.host_id === id)?.name ?? '';

	const step = new PasskeyStep();
	onMount(() => void step.start());
	let sending = $state(false);
	let message = $state('');
	const busy = $derived(sending || step.waiting);

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (busy || !(await step.pass())) return;
		sending = true;
		message = '';
		try {
			await apiCall(fetch, `/v1/orgs/${orgId}/relay`, { method: 'PUT', body: relayBody(fields, rows) });
			onsaved();
		} catch (err) {
			if (err instanceof ApiError && err.code === 'step_up_required') step.again();
			message = failureMessage(err);
			await tick();
			document.getElementById(`${uid}-error`)?.focus();
		}
		sending = false;
	}
</script>

<form id="relay-setup" class="grid min-w-0 gap-4" onsubmit={save} aria-labelledby="{uid}-title">
	<div class="grid gap-1">
		<h3 id="{uid}-title" class="text-lg font-semibold tracking-tight">{t('relay_setup')}</h3>
		<p class="text-muted-foreground text-sm">{t('relay_setup_about')}</p>
	</div>
	{#if message}
		<div id="{uid}-error" tabindex="-1" class="min-w-0 rounded-md outline-none"><Notice tone="error"><MessageText text={message} /></Notice></div>
	{/if}
	{#each RELAY_FIELDS as field (field)}
		{@const help = HELP[field]}
		<div class="grid gap-1.5">
			<Label for="{uid}-{field}">{t(RELAY_LABEL[field])}</Label>
			<Input id="{uid}-{field}" class="font-mono" bind:value={fields[field]} required maxlength={500} autocomplete="off" autocapitalize="none" spellcheck="false" aria-describedby={help ? `${uid}-${field}-help` : undefined} />
			{#if help}<p id="{uid}-{field}-help" class="text-muted-foreground text-sm">{t(help)}</p>{/if}
		</div>
	{/each}

	<div id="relay-hosts" class="grid gap-1">
		<h4 class="font-semibold">{t('host_list')}</h4>
		<p class="text-muted-foreground text-sm">{t('relay_hosts_about')}</p>
	</div>
	{#each rows as row, index (index)}
		{@const block = hostBlock(setup.scripts.host_setup, fields, row.host_id)}
		<fieldset class="border-border grid min-w-0 gap-3 rounded-lg border p-3">
			<legend class="px-1 text-sm font-medium">{nameOf(row.host_id) || t('relay_host_new')}</legend>
			<div class="grid gap-1.5">
				<Label for="{uid}-host-{index}">{t('relay_host')}</Label>
				<Select.Root type="single" bind:value={row.host_id}>
					<Select.Trigger id="{uid}-host-{index}" class="w-full min-w-0"><Select.Value>{nameOf(row.host_id) || t('route_choose')}</Select.Value></Select.Trigger>
					<Select.Content>
						{#each hosts.filter((host) => host.id === row.host_id || !rows.some((other) => other.host_id === host.id)) as host (host.id)}
							<Select.Item value={host.id} label={host.name}>{host.name}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</div>
			<div class="grid gap-3 sm:grid-cols-[minmax(0,1fr)_7rem]">
				<div class="grid gap-1.5">
					<Label for="{uid}-address-{index}">{t('relay_host_address')}</Label>
					<Input id="{uid}-address-{index}" class="font-mono" bind:value={row.address} required maxlength={60} autocomplete="off" autocapitalize="none" spellcheck="false" />
				</div>
				<div class="grid gap-1.5">
					<Label for="{uid}-port-{index}">{t('relay_host_port')}</Label>
					<Input id="{uid}-port-{index}" class="font-mono" bind:value={row.port} required inputmode="numeric" pattern="[0-9]{'{1,5}'}" autocomplete="off" />
				</div>
			</div>
			{#if row.host_id && row.host_id === setup.server_host_id}
				<p class="text-sm">{t('relay_own_about')}</p>
			{:else if block}
				<div class="grid min-w-0 gap-2">
					<p class="text-sm">{t('relay_host_block_about')}</p>
					<CommandBlock command={block} label={t('ssh_removal_copy')} ariaLabel={t('relay_host_block', { host: nameOf(row.host_id) })} />
				</div>
			{:else}
				<p class="text-muted-foreground text-sm">{t('relay_host_block_wait')}</p>
			{/if}
			<div class="grid gap-1.5">
				<Label for="{uid}-key-{index}">{t('relay_host_key')}</Label>
				<Input id="{uid}-key-{index}" class="font-mono" bind:value={row.host_key} required maxlength={200} autocomplete="off" autocapitalize="none" spellcheck="false" />
			</div>
			{#if isOff(row.host_id)}
				<div class="flex items-start gap-2">
					<Checkbox id="{uid}-on-{index}" bind:checked={row.turn_on} />
					<Label for="{uid}-on-{index}" class="leading-normal">{t('relay_host_on')}</Label>
				</div>
			{/if}
			{#if rows.length > 1}<div><Button type="button" variant="outline" size="sm" onclick={() => rows.splice(index, 1)}>{t('relay_host_out')}</Button></div>{/if}
		</fieldset>
	{/each}
	<div><Button type="button" variant="outline" size="sm" onclick={() => rows.push(blank())}><Plus class="size-4" />{t('relay_host_add')}</Button></div>
	<PasskeyNote {step} {busy} asks={t('bstore_asks_passkey')} needs={t('relay_needs_passkey')} />
	<div><Button type="submit" disabled={busy || !step.ready || rows.some((row) => !row.host_id)}>{t('common_save')}</Button></div>
</form>
