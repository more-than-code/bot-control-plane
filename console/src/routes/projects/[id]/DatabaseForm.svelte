<script lang="ts">
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, tick, untrack, type Snippet } from 'svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import type { EnvSet, Host } from '$lib/api-types';
	import { imageHostBlockReason, networkChoices, openSharedNetworks } from '$lib/catalog';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import {
		KEEP_DAILY_MAX,
		KEEP_HOURLY_MAX,
		keepsLess,
		networkText,
		SCHEDULE_KINDS,
		scheduleKindText,
		TIME,
		WEEKDAYS,
		weekdayText,
		type Database,
		type ScheduleKind,
		type Weekday
	} from '$lib/database-shape';
	import { formatClock } from '$lib/format';
	import { enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';
	import { timeZoneSource } from '$lib/time-zone';

	/** Add a database, or change what a backup of it does. It names the secret with the connection URL, never its value. */
	let {
		database = null,
		hosts,
		envSets,
		projectSlug,
		action,
		message = null,
		stepUp = false,
		onSettled,
		cancel
	}: {
		/** Null adds one. */
		database?: Database | null;
		hosts: Host[];
		envSets: EnvSet[];
		projectSlug: string;
		action: string;
		message?: string | null;
		/** The API asked for the passkey check on the last save. */
		stepUp?: boolean;
		/** With the result's type and the name that was sent. */
		onSettled: (result: string, name: string) => void;
		cancel: Snippet;
	} = $props();

	const uid = $props.id();
	const errorId = `${uid}-error`;
	const zones = timeZoneSource();

	// The form follows what was typed, not a refresh of the list behind it.
	const saved = untrack(() => database);
	const usable = $derived(hosts.filter((host) => host.access_level === 'deploy' && host.revoked_at == null && imageHostBlockReason(host) == null));
	const draft = $state({
		name: saved?.name ?? '',
		host: saved?.host_id ?? untrack(() => (usable.length === 1 ? usable[0].id : '')),
		url: saved?.url_ref ?? '',
		readUrl: saved?.read_url_ref ?? '',
		network: saved?.network ?? 'project',
		networks: saved?.networks ?? [],
		schemas: (saved?.schemas ?? ['public']).join(', '),
		every: (saved?.schedule.every ?? 'hourly') as ScheduleKind,
		at: saved?.schedule.at || '03:00',
		day: (saved?.schedule.day || 'sunday') as Weekday,
		hourly: saved?.keep.hourly_days ?? 2,
		daily: saved?.keep.daily_days ?? 31,
		test: (saved?.test ?? 'weekly') === 'weekly'
	});

	const hostChoices = $derived([
		...usable.map((host) => ({ id: host.id, name: host.name })),
		// A saved host that is not usable now still shows, so the form never changes it silently.
		...(saved && !usable.some((host) => host.id === saved.host_id) ? [{ id: saved.host_id, name: saved.host_name || t('status_unknown') }] : [])
	]);
	const secrets = $derived(envSets.flatMap((set) => set.keys.filter((key) => key.is_secret).map((key) => `${set.name}.${key.key}`)));
	const urlChoices = $derived(saved && !secrets.includes(saved.url_ref) ? [...secrets, saved.url_ref] : secrets);
	const readChoices = $derived(saved?.read_url_ref && !secrets.includes(saved.read_url_ref) ? [...secrets, saved.read_url_ref] : secrets);
	const networks = $derived(networkChoices(openSharedNetworks(hosts.filter((host) => host.id === draft.host), projectSlug), draft.networks));
	const timed = $derived(draft.every === 'daily' || draft.every === 'weekly');
	const localTime = $derived.by(() => {
		const at = draft.at.slice(0, 5);
		return timed && TIME.test(at) ? formatClock(`${new Date().toISOString().slice(0, 10)}T${at}:00Z`, zones?.current, true) : null;
	});

	// Keeping copies for a shorter time deletes some sooner, so the API asks for a passkey check.
	const step = new PasskeyStep();
	const shorter = $derived(saved != null && keepsLess(saved.keep, { hourly_days: Number(draft.hourly), daily_days: Number(draft.daily) }));
	const guarded = $derived(shorter || stepUp);
	let sending = $state(false);
	const busy = $derived(sending || step.waiting);
	onMount(() => {
		if (saved) void step.start();
	});

	const submit: SubmitFunction = async ({ cancel: stop, formData }) => {
		if (busy || (guarded && !(await step.pass()))) return stop();
		sending = true;
		const name = String(formData.get('name') ?? '').trim();
		return async ({ result, update }) => {
			sending = false;
			await update({ reset: false });
			if (result.type === 'failure' && result.data?.stepUp) step.again();
			onSettled(result.type, name);
			await tick();
			if (result.type === 'failure') document.getElementById(errorId)?.focus();
		};
	};
</script>

<form method="POST" {action} class="grid gap-4" use:enhance={submit}>
	<Input type="hidden" name="mode" value={saved ? 'edit' : 'create'} />
	{#if message}
		<div id={errorId} tabindex="-1" class="max-w-full min-w-0 rounded-md break-words focus-visible:ring-3 focus-visible:ring-ring">
			<Notice tone="error"><MessageText text={message} /></Notice>
		</div>
	{/if}
	{#if saved}
		<Input type="hidden" name="name" value={saved.name} />
	{:else}
		<div class="grid gap-1.5">
			<Label for="{uid}-name">{t('common_name')}</Label>
			<Input id="{uid}-name" name="name" bind:value={draft.name} required maxlength={24} autocomplete="off" autocapitalize="none" spellcheck="false" aria-describedby="{uid}-name-help" />
			<p id="{uid}-name-help" class="text-muted-foreground text-sm">{t('db_name_help')}</p>
		</div>
	{/if}
	<div class="grid gap-1.5">
		<Label for="{uid}-host">{t('db_host')}</Label>
		<Select.Root type="single" name="host_id" bind:value={draft.host}>
			<Select.Trigger id="{uid}-host" class="w-full min-w-0" aria-describedby="{uid}-host-help">
				<Select.Value>{hostChoices.find((host) => host.id === draft.host)?.name ?? t('route_choose')}</Select.Value>
			</Select.Trigger>
			<Select.Content>
				{#each hostChoices as host (host.id)}
					<Select.Item value={host.id} label={host.name}>{host.name}</Select.Item>
				{/each}
			</Select.Content>
		</Select.Root>
		<p id="{uid}-host-help" class="text-muted-foreground text-sm">{hostChoices.length === 0 ? t('db_no_hosts') : t('db_host_help')}</p>
	</div>
	<div class="grid gap-1.5">
		<Label for="{uid}-url">{t('db_url')}</Label>
		<Select.Root type="single" name="url_ref" bind:value={draft.url}>
			<Select.Trigger id="{uid}-url" class="w-full min-w-0" aria-describedby="{uid}-url-help">
				<Select.Value class="truncate">{draft.url || t('route_choose')}</Select.Value>
			</Select.Trigger>
			<Select.Content class="max-w-[calc(100vw-2rem)]">
				{#each urlChoices as ref (ref)}
					<Select.Item value={ref} label={ref}><span class="min-w-0 break-all whitespace-normal">{ref}</span></Select.Item>
				{/each}
			</Select.Content>
		</Select.Root>
		<p id="{uid}-url-help" class="text-muted-foreground text-sm">{urlChoices.length === 0 ? t('db_no_secrets') : t('db_url_help')}</p>
	</div>
	{#if readChoices.length > 0}
		<div class="grid gap-1.5">
			<Label for="{uid}-read-url">{t('db_read_url')}</Label>
			<Input type="hidden" name="read_url_ref" value={draft.readUrl} />
			<Select.Root type="single" bind:value={draft.readUrl}>
				<Select.Trigger id="{uid}-read-url" class="w-full min-w-0" aria-describedby="{uid}-read-url-help">
					<Select.Value class="truncate">{draft.readUrl || t('db_read_url_none')}</Select.Value>
				</Select.Trigger>
				<Select.Content class="max-w-[calc(100vw-2rem)]">
					<Select.Item value="" label={t('db_read_url_none')}>{t('db_read_url_none')}</Select.Item>
					{#each readChoices as ref (ref)}
						<Select.Item value={ref} label={ref}><span class="min-w-0 break-all whitespace-normal">{ref}</span></Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>
			<p id="{uid}-read-url-help" class="text-muted-foreground text-sm">{t('db_read_url_help')}</p>
		</div>
	{/if}
	<div class="grid gap-1.5">
		<Label for="{uid}-network">{t('db_network')}</Label>
		<Select.Root type="single" name="network" bind:value={draft.network}>
			<Select.Trigger id="{uid}-network" class="w-full min-w-0" aria-describedby="{uid}-network-help">
				<Select.Value>{networkText({ network: draft.network, networks: [] })}</Select.Value>
			</Select.Trigger>
			<Select.Content>
				{#each ['project', 'host'] as const as value (value)}
					{@const label = networkText({ network: value, networks: [] })}
					<Select.Item {value} {label}>{label}</Select.Item>
				{/each}
			</Select.Content>
		</Select.Root>
		<p id="{uid}-network-help" class="text-muted-foreground text-sm">{t('db_network_help')}</p>
	</div>
	{#if draft.network === 'project' && networks.length > 0}
		<div class="grid gap-1.5" role="group" aria-labelledby="{uid}-networks">
			<p id="{uid}-networks" class="text-sm font-medium">{t('editor_networks')}</p>
			<Input type="hidden" name="networks" value={draft.networks.join(',')} />
			{#each networks as choice (choice.name)}
				<Label class="flex min-h-11 min-w-0 items-center gap-2 font-normal sm:min-h-0">
					<Checkbox
						checked={draft.networks.includes(choice.name)}
						onCheckedChange={(on) => (draft.networks = on === true ? [...draft.networks, choice.name] : draft.networks.filter((name) => name !== choice.name))}
					/>
					<span class="font-mono break-all">{choice.name}</span>
				</Label>
			{/each}
		</div>
	{/if}
	<div class="grid gap-1.5">
		<Label for="{uid}-schemas">{t('db_schemas')}</Label>
		<Input id="{uid}-schemas" name="schemas" bind:value={draft.schemas} required autocomplete="off" autocapitalize="none" spellcheck="false" aria-describedby="{uid}-schemas-help" />
		<p id="{uid}-schemas-help" class="text-muted-foreground text-sm">{t('db_schemas_help')}</p>
	</div>
	<div class="grid gap-3 sm:grid-cols-2">
		<div class="grid content-start gap-1.5">
			<Label for="{uid}-every">{t('db_schedule')}</Label>
			<Select.Root type="single" name="every" bind:value={draft.every}>
				<Select.Trigger id="{uid}-every" class="w-full min-w-0"><Select.Value>{scheduleKindText(draft.every)}</Select.Value></Select.Trigger>
				<Select.Content>
					{#each SCHEDULE_KINDS as value (value)}
						<Select.Item {value} label={scheduleKindText(value)}>{scheduleKindText(value)}</Select.Item>
					{/each}
				</Select.Content>
			</Select.Root>
		</div>
		{#if draft.every === 'weekly'}
			<div class="grid content-start gap-1.5">
				<Label for="{uid}-day">{t('db_day')}</Label>
				<Select.Root type="single" name="day" bind:value={draft.day}>
					<Select.Trigger id="{uid}-day" class="w-full min-w-0"><Select.Value>{weekdayText(draft.day)}</Select.Value></Select.Trigger>
					<Select.Content>
						{#each WEEKDAYS as value (value)}
							<Select.Item {value} label={weekdayText(value)}>{weekdayText(value)}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</div>
		{/if}
		{#if timed}
			<div class="grid content-start gap-1.5">
				<Label for="{uid}-at">{t('db_time')}</Label>
				<Input id="{uid}-at" name="at" type="time" bind:value={draft.at} required aria-describedby="{uid}-at-local" />
				<p id="{uid}-at-local" class="text-muted-foreground text-sm">{localTime ? t('db_time_local', { time: localTime }) : ''}</p>
			</div>
		{/if}
	</div>
	<div class="grid gap-3 sm:grid-cols-2">
		<div class="grid content-end gap-1.5">
			<Label for="{uid}-hourly">{t('db_keep_hourly')}</Label>
			<Input id="{uid}-hourly" name="hourly_days" type="number" inputmode="numeric" min={1} max={KEEP_HOURLY_MAX} bind:value={draft.hourly} required />
		</div>
		<div class="grid content-end gap-1.5">
			<Label for="{uid}-daily">{t('db_keep_daily')}</Label>
			<Input id="{uid}-daily" name="daily_days" type="number" inputmode="numeric" min={1} max={KEEP_DAILY_MAX} bind:value={draft.daily} required />
		</div>
	</div>
	<div class="grid gap-1.5">
		<Input type="hidden" name="test" value={draft.test ? 'weekly' : 'off'} />
		<Label class="flex min-h-11 items-center gap-2 font-normal sm:min-h-0">
			<Checkbox bind:checked={draft.test} aria-describedby="{uid}-test-help" />
			{t('db_test_weekly')}
		</Label>
		<p id="{uid}-test-help" class="text-muted-foreground text-sm">{t('db_test_help')}</p>
	</div>
	{#if guarded}
		<PasskeyNote {step} {busy} asks={t('db_shorter')} needs={t('db_shorter_passkey')} />
	{/if}
	<div class="flex flex-wrap items-center gap-2">
		<Button type="submit" disabled={busy || draft.host === '' || draft.url === '' || (guarded && !step.ready)}>{saved ? t('common_save') : t('db_add')}</Button>
		{@render cancel()}
	</div>
</form>
