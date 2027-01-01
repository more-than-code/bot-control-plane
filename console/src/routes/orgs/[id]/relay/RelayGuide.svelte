<script lang="ts">
	import { onMount, tick, untrack, type Snippet } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import * as Select from '@more-than-code/product-kit-web/select';
	import { Textarea } from '@more-than-code/product-kit-web/textarea';
	import { invalidate } from '$app/navigation';
	import { ApiError, apiCall, failureMessage } from '$lib/api';
	import type { Host } from '$lib/api-types';
	import CopyRow from '$lib/components/CopyRow.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import StepList from '$lib/components/StepList.svelte';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { t } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';
	import { ADD_STEPS, draftFor, dropDraft, GUIDE_STEPS, guideStore, hostAddress, hostLine, hostText, isDraftKey, keepDraft, NEW_DRAFT, relayLine, relayStarted, setupPage, setupText, withHost, type GuideDraft, type GuideStep, type LeftHost } from '$lib/relay-guide';
	import { fingerprintOf, relayBody, type RelaySetup } from '$lib/relay-setup';
	import { GOOGLE_SHELL, parseSshAccess, whyText, type SshAccess } from '$lib/ssh-access';

	/** After this long without the relay the guide says where to look. */
	const LATE_MS = 3 * 60_000;

	/** The guide's steps (docs/spec-ssh-relay-setup.md), built like Add a host. It gives text to paste and never a command. */
	let {
		orgId,
		setup,
		hosts,
		add,
		from,
		done,
		onleft,
		cancel
	}: {
		orgId: string;
		setup: RelaySetup;
		hosts: readonly Host[];
		/** One more host for a relay that runs already. */
		add: boolean;
		/** Where to start without a kept draft. */
		from: GuideStep;
		done: () => void;
		/** Called before a save that puts another relay in the place of the one with these hosts. */
		onleft: (hosts: readonly LeftHost[]) => void;
		cancel: Snippet;
	} = $props();

	const uid = $props.id();
	const store = guideStore();
	const start = (): GuideDraft => untrack(() => draftFor(store, orgId, setup.relay) ?? { ...NEW_DRAFT, add, step: from });
	let draft = $state<GuideDraft>(start());

	const relay = $derived(setup.relay);
	const made = $derived(relayLine(draft.line));
	/** The relay that a host is set up for: the one just made, or the one that is there. */
	const fields = $derived(made ?? relay);
	/** The save puts another relay in the place of this one. Its hosts trust another key, so they are left out. */
	const replaced = $derived(made && relay && made.ca_key !== relay.ca_key ? relay : null);
	const leaving = $derived(replaced?.hosts.filter((host) => host.host_id !== draft.host) ?? []);
	const steps = $derived<readonly GuideStep[]>(draft.add ? ADD_STEPS : GUIDE_STEPS);
	// Both later steps are about a relay that is saved.
	const step = $derived<GuideStep>((draft.step === 'start' || draft.step === 'try') && !relay ? (made ? 'host' : steps[0]) : steps.includes(draft.step) ? draft.step : steps[0]);
	const at = $derived(steps.indexOf(step));

	const choices = $derived(hosts.filter((host) => host.id !== setup.server_host_id));
	const hostId = $derived(draft.host || (step === 'try' ? (relay?.hosts[0]?.host_id ?? '') : ''));
	const hostName = $derived(hosts.find((host) => host.id === hostId)?.name ?? relay?.hosts.find((host) => host.host_id === hostId)?.name ?? '');
	const port = $derived(draft.port.trim());
	const portOk = $derived(/^\d{1,5}$/.test(port) && Number(port) > 0 && Number(port) < 65536);
	const approve = $derived(new URL(setup.approve_at).hostname);

	let trusted = $state('');
	$effect(() => {
		const key = fields?.ca_key.split(' ')[1];
		trusted = '';
		if (key) void fingerprintOf(key).then((name) => (trusted = name));
	});
	const line = $derived(hostLine(draft.pasted));
	const wrong = $derived(!draft.pasted.trim() ? null : !line ? 'bad' : line.id !== draft.host ? 'other' : trusted && line.ca !== trusted ? 'key' : null);
	const address = $derived(draft.address.trim() ? hostAddress(draft.address) : null);
	let typing = $state(false);

	// Kept from the first thing that would be lost, so that a phone may drop this page.
	$effect(() => {
		const kept = $state.snapshot(draft);
		if (kept.step !== steps[0] || kept.host || kept.pasted || kept.line) keepDraft(store, orgId, kept);
	});
	/** The setup page brought its line to another tab of this browser. */
	function elsewhere(event: StorageEvent) {
		const kept = isDraftKey(event.key, orgId) ? draftFor(store, orgId, setup.relay) : null;
		if (kept && kept.line !== draft.line) draft = kept;
	}

	const started = $derived(relay != null && relayStarted(relay));
	let late = $state(false);
	$effect(() => {
		if (step !== 'start' || started) return;
		late = false;
		const timer = setTimeout(() => (late = true), LATE_MS);
		const stop = startHostsRefresh({ doc: document, ms: 5_000, refresh: () => invalidate('org:relay') });
		return () => {
			clearTimeout(timer);
			stop();
		};
	});

	let access = $state.raw<SshAccess | null>(null);
	const tried = $derived(access?.last_login_at != null);
	const failure = $derived(access?.sessions[0]?.state === 'failed' ? access.sessions[0].failure : '');
	$effect(() => {
		if (step !== 'try' || !hostId || tried) return;
		const read = async () => {
			access = parseSshAccess(await apiCall(fetch, `/v1/hosts/${hostId}/ssh-access`));
		};
		void read().catch(() => {});
		return startHostsRefresh({ doc: document, ms: 5_000, refresh: read });
	});

	const passkey = new PasskeyStep();
	onMount(() => void passkey.start());
	let sending = $state(false);
	let message = $state('');
	const busy = $derived(sending || passkey.waiting);
	const last = $derived(at === steps.length - 1);
	const blocked = $derived(
		step === 'create' ? !made || !draft.mail : step === 'host' ? busy || !passkey.ready || !fields || !line || !trusted || wrong != null || address !== 'ok' || !portOk : step === 'start' ? !started : false
	);

	const DONE = { passkey: 'rguide_d_passkey', create: 'rguide_d_create', host: 'rguide_d_host', start: 'rguide_d_start', try: 'rguide_t_try' } as const;
	const titles = $derived(steps.map((key, index) => ({ title: index < at ? t(DONE[key], { address: fields?.address ?? '', host: hostName }) : t(`rguide_t_${key}`) })));

	function go(by: number) {
		message = '';
		draft.step = steps[at + by];
	}

	function pick(id: string) {
		const held = relay?.hosts.find((host) => host.host_id === id);
		draft = { ...draft, host: id, address: held?.address ?? '', port: String(held?.port ?? 22), pasted: '' };
	}

	async function save() {
		if (blocked || !fields || !line || !(await passkey.pass())) return;
		sending = true;
		message = '';
		try {
			const held = replaced ? [] : (relay?.hosts ?? []);
			// Remembered first, in case the answer is lost. While a host is still the relay's, nobody is told that it is left.
			if (leaving.length > 0) onleft(leaving);
			await apiCall(fetch, `/v1/orgs/${orgId}/relay`, { method: 'PUT', body: relayBody(fields, withHost(held, { host_id: draft.host, address: draft.address.trim(), port, host_key: line.key })) });
			await invalidate('org:relay');
			go(1);
		} catch (err) {
			if (err instanceof ApiError && err.code === 'step_up_required') passkey.again();
			message = failureMessage(err);
			await tick();
			document.getElementById(`${uid}-error`)?.focus();
		}
		sending = false;
	}

	function finish() {
		dropDraft(store, orgId);
		done();
	}
</script>

<svelte:window onstorage={elsewhere} />

{#snippet out(href: string, text: string)}
	<Button {href} variant="outline" class="h-auto max-w-full justify-self-start py-2 text-left whitespace-normal max-sm:min-h-11" target="_blank" rel="noopener noreferrer">{text}<ExternalLink class="size-4" aria-hidden="true" /><span class="sr-only">{t('addhost_new_tab')}</span></Button>
{/snippet}

{#snippet page(part: string, text: string)}
	<div class="grid justify-items-start gap-1">
		{@render out(setupPage(setup.approve_at, part), text)}
		<p class="text-muted-foreground" translate="no">{approve}</p>
	</div>
{/snippet}

{#snippet replaces()}
	{#if replaced}
		<Notice tone="warning">{t('rguide_replaces', { address: replaced.address })}{#if leaving.length > 0}{' '}{t('rguide_replaces_hosts', { hosts: leaving.map((host) => host.name).join(t('who_ssh_comma')) })}{/if}</Notice>
	{/if}
{/snippet}

{#snippet waiting(ok: boolean, yes: string, no: string)}
	<p class="flex items-center gap-2" role="status">
		{#if ok}<Check class="text-primary size-4 shrink-0" aria-hidden="true" />{yes}{:else}<LoaderCircle class="text-muted-foreground size-4 shrink-0 motion-safe:animate-spin" aria-hidden="true" /><span class="text-muted-foreground">{no}</span>{/if}
	</p>
{/snippet}

<p class="sr-only" role="status">{t('addhost_step_of', { n: at + 1, total: steps.length, title: titles[at].title })}</p>
<StepList steps={titles} now={at + 1} heading="p">
	<div class="mt-2 grid min-w-0 gap-3 text-sm">
		{#if step === 'passkey'}
			<p>{t('rguide_passkey_about')}</p>
			{@render page('', t('rguide_open'))}
			<p class="text-muted-foreground">{t('rguide_passkey_two')}</p>
		{:else if step === 'create'}
			<p>{t('rguide_create_about')}</p>
			{@render page('create', t('rguide_open'))}
			<div class="grid justify-items-start gap-1">
				{@render out(GOOGLE_SHELL, t('rguide_shell'))}
				<p class="text-muted-foreground">{t('rguide_create_phone')}</p>
			</div>
			<p>{t('rguide_create_back')}</p>
			{#if !made}
				<div class="grid gap-1.5">
					<Label for="{uid}-line">{t('rguide_line')}</Label>
					<Textarea id="{uid}-line" class="field-sizing-fixed font-mono" rows={3} bind:value={draft.line} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={draft.line.trim() ? true : undefined} aria-describedby={draft.line.trim() ? `${uid}-line-bad` : undefined} />
					{#if draft.line.trim()}<p id="{uid}-line-bad" class="text-destructive">{t('rguide_line_bad')}</p>{/if}
				</div>
			{:else}
				<div class="grid gap-1" role="status">
					<p class="flex items-center gap-2 font-medium"><Check class="text-primary size-4 shrink-0" aria-hidden="true" />{t('rguide_created', { address: made.address })}</p>
					<p class="text-muted-foreground">{t('rguide_same_key')}</p>
					<p class="font-mono text-xs break-all" translate="no">{trusted}</p>
				</div>
				{@render replaces()}
				<div class="grid gap-1">
					<div class="flex items-start gap-2">
						<Checkbox id="{uid}-mail" bind:checked={draft.mail} aria-describedby="{uid}-mail-about" />
						<Label for="{uid}-mail" class="leading-normal">{t('rguide_mail')}</Label>
					</div>
					<p id="{uid}-mail-about" class="text-muted-foreground">{t('rguide_mail_about')}</p>
				</div>
			{/if}
			<p class="text-muted-foreground">{t('rguide_rule', { address: approve })}</p>
		{:else if step === 'host'}
			<div class="grid gap-1.5">
				<Label for="{uid}-host">{t('relay_host')}</Label>
				<Select.Root type="single" bind:value={() => draft.host, pick}>
					<Select.Trigger id="{uid}-host" class="w-full min-w-0"><Select.Value>{hostName || t('route_choose')}</Select.Value></Select.Trigger>
					<Select.Content>
						{#each choices as host (host.id)}<Select.Item value={host.id} label={host.name}>{host.name}</Select.Item>{/each}
					</Select.Content>
				</Select.Root>
			</div>
			{#if draft.host && fields}
				<p>{t('rguide_host_about', { host: hostName })}</p>
				{@render page(`host=${draft.host}`, t('rguide_host_open', { host: hostName }))}
				<div class="grid gap-1.5">
					<Label for="{uid}-pasted">{t('rguide_host_line')}</Label>
					<Textarea id="{uid}-pasted" class="field-sizing-fixed font-mono" rows={3} bind:value={draft.pasted} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={wrong ? true : undefined} aria-describedby="{uid}-pasted-says" />
					<p id="{uid}-pasted-says" class={wrong ? 'text-destructive' : 'text-muted-foreground'} aria-live="polite">
						{#if wrong}{t(`rguide_host_${wrong}`, { host: hostName })}{:else if line && trusted}{t('rguide_host_ok', { host: hostName })}{/if}
					</p>
				</div>
				<div class="grid gap-3 sm:grid-cols-[minmax(0,1fr)_7rem]">
					<div class="grid content-start gap-1.5">
						<Label for="{uid}-address">{t('rguide_address', { host: hostName })}</Label>
						<Input id="{uid}-address" class="font-mono" bind:value={draft.address} oninput={() => (typing = true)} onblur={() => (typing = false)} maxlength={60} autocomplete="off" autocapitalize="none" spellcheck="false" aria-invalid={address === 'private' || (address === 'bad' && !typing) ? true : undefined} aria-describedby="{uid}-address-says" />
						<p id="{uid}-address-says" class="text-destructive" aria-live="polite">{#if address === 'private'}{t('rguide_address_private')}{:else if address === 'bad' && !typing}{t('rguide_address_bad')}{/if}</p>
					</div>
					<div class="grid content-start gap-1.5">
						<Label for="{uid}-port">{t('relay_host_port')}</Label>
						<Input id="{uid}-port" class="font-mono" bind:value={draft.port} aria-invalid={portOk ? undefined : true} inputmode="numeric" maxlength={5} autocomplete="off" />
					</div>
				</div>
				<p>{t('rguide_firewall', { port, address: fields.address })}</p>
				<p class="text-muted-foreground">{t('relay_hosts_about')}</p>
				{@render replaces()}
				<PasskeyNote step={passkey} {busy} asks={t('bstore_asks_passkey')} needs={t('relay_needs_passkey')} />
			{/if}
			{#if message}
				<div id="{uid}-error" tabindex="-1" class="min-w-0 rounded-md outline-none"><Notice tone="error"><MessageText text={message} /></Notice></div>
			{/if}
		{:else if step === 'start' && relay}
			<p>{t('rguide_start_about')}</p>
			{@render page('start', t('rguide_open'))}
			{@render out(GOOGLE_SHELL, t('rguide_shell'))}
			<CopyRow label={t('rguide_text')} value={setupText(relay)} />
			{#if line}<CopyRow label={t('rguide_text_host', { host: hostName })} value={hostText(line)} />{/if}
			{@render waiting(started, t('rguide_started', { hosts: relay.hosts.map((host) => host.name).join(t('who_ssh_comma')) }), t('rguide_wait'))}
			{#if late && !started}
				<p>{t('rguide_late')}</p>
				{#if relay.url}{@render out(relay.url, t('rguide_late_page'))}{/if}
			{/if}
			<p class="text-muted-foreground">{t('rguide_rule', { address: approve })}</p>
		{:else if step === 'try' && relay}
			<p>{t('rguide_try_about')}</p>
			<CopyRow label={t('rguide_message')} value={t('rguide_prompt', { host: hostName })} />
			{@render waiting(tried, t('rguide_tried', { host: hostName }), t('rguide_try_wait', { host: hostName }))}
			{#if !tried && failure}
				<Notice tone="warning">{whyText(failure)}{' '}{#if failure === 'unreachable'}{t('rguide_fail_unreachable', { host: hostName, port, address: relay.address })}{:else if failure === 'host_key_mismatch' || failure === 'login_refused'}{t('rguide_fail_host', { host: hostName })}{/if}</Notice>
			{/if}
		{/if}
	</div>
</StepList>
<div class="mt-5 flex flex-wrap items-center gap-2">
	{#if last}
		<Button type="button" disabled={blocked} onclick={finish}>{t('addhost_finish')}</Button>
	{:else if step === 'host'}
		<Button type="button" disabled={blocked} onclick={save}>{t('rguide_save')}</Button>
	{:else}
		<Button type="button" disabled={blocked} onclick={() => go(1)}>{t(step === 'passkey' ? 'rguide_made' : 'addhost_next')}</Button>
	{/if}
	{#if at > 0}
		<Button type="button" variant="outline" disabled={busy} onclick={() => go(-1)}>{t('addhost_back')}</Button>
	{:else}
		{@render cancel()}
	{/if}
</div>
