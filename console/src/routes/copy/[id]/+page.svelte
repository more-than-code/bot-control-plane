<script lang="ts">
	import { applyAction, enhance } from '$lib/forms';
	import { invalidateAll } from '$app/navigation';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, tick } from 'svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalWho } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { failureMessage } from '$lib/api';
	import { copyWho } from '$lib/approval-who';
	import { blockedText, COPY_TEXT, copyTitle, passkeyNeed, type PasskeyNeed } from '$lib/copy-request';
	import { t } from '$lib/i18n';
	import { loadPasskeys, passkeyUnsupported, prepareAdd, prepareCheck, preparedFresh, runAdd, runCheck, type Prepared } from '$lib/passkey';

	let { data, form } = $props();

	const request = $derived(data.request);
	const copied = $derived(form != null && 'copied' in form && typeof form.copied === 'number' ? form.copied : null);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message);
	const open = $derived(data.view === 'form' && request != null && copied == null && !declined);
	const outcome = $derived(copied != null || declined || message || data.view === 'form' || data.view === 'error' ? null : t(COPY_TEXT[data.view]));

	// Every key that can be copied starts ticked. The person's changes stay when the page loads again.
	let unticked = $state<Record<string, boolean>>({});
	const posted = $derived((request?.keys ?? []).filter((key) => key.can_copy && !unticked[key.to]).map((key) => key.to));

	/**
	 * The passkey check before Approve, as Show value does it. A ceremony is prepared before the tap, so the tap starts
	 * the browser prompt at once (Safari needs that). The API checks it again: `need` only picks what the page offers.
	 */
	let need = $state<PasskeyNeed | null>(null);
	let checkedUntil = 0;
	let check: Prepared<PublicKeyCredentialRequestOptions> | null = null;
	let add: Prepared<PublicKeyCredentialCreationOptions> | null = null;
	let passkeyError = $state('');
	let waiting = $state(false);
	let sending = $state(false);
	const busy = $derived(waiting || sending);

	/** Prepares the next ceremony. A failure waits for the tap, which prepares again and says what went wrong. */
	async function prepare(next: PasskeyNeed) {
		need = next;
		try {
			if (next === 'check') check = await prepareCheck();
			if (next === 'add') add = await prepareAdd('');
		} catch {
			// See above.
		}
	}

	function passed() {
		// The API keeps a check for 5 minutes; ask again a little earlier.
		checkedUntil = Date.now() + 4 * 60_000;
		need = 'none';
	}

	onMount(async () => {
		if (!open) return;
		try {
			const status = await loadPasskeys();
			if (status.checked_until != null) checkedUntil = Date.parse(status.checked_until);
			await prepare(passkeyNeed(status, passkeyUnsupported() == null));
		} catch (err) {
			passkeyError = failureMessage(err);
			await prepare('check');
		}
	});

	/** Runs one ceremony from a tap: true when the API accepted it. Its prompt starts before any other await when it is ready. */
	async function ceremony(kind: 'check' | 'add'): Promise<boolean> {
		passkeyError = '';
		waiting = true;
		try {
			let result;
			if (kind === 'check') {
				const ready = check && preparedFresh(check) ? check : await prepareCheck();
				check = null;
				result = await runCheck(ready);
			} else {
				const ready = add && preparedFresh(add) ? add : await prepareAdd('');
				add = null;
				result = await runAdd(ready);
			}
			if (result.ok) {
				passed();
				return true;
			}
			passkeyError = result.message;
		} catch (err) {
			passkeyError = failureMessage(err);
		} finally {
			waiting = false;
		}
		void prepare(kind);
		return false;
	}

	async function addPasskey() {
		if (!busy && (await ceremony('add'))) {
			await tick();
			document.getElementById('copy-approve')?.focus();
		}
	}

	/** Shows the answer first, then loads the page again, so its outcome is never replaced by "already used". */
	const settle =
		(): ReturnType<SubmitFunction> =>
		async ({ result }) => {
			sending = false;
			await applyAction(result);
			const answer = result.type === 'failure' ? result.data : null;
			if (answer?.stepUp) void prepare('check');
			if (result.type === 'success' || answer?.stale) await invalidateAll();
			await tick();
			document.getElementById('copy-result')?.focus();
		};

	const approve: SubmitFunction = async ({ cancel }) => {
		if (busy || (need !== 'none' && need !== 'check')) return cancel();
		if ((need === 'check' || Date.now() >= checkedUntil) && !(await ceremony('check'))) return cancel();
		sending = true;
		return settle();
	};

	const decline: SubmitFunction = ({ cancel }) => {
		if (busy) return cancel();
		sending = true;
		return settle();
	};
</script>

<svelte:head>
	<title>{t('envcopy_title')} · Deploybot</title>
</svelte:head>

{#snippet ceremonyState()}
	{#if passkeyError}
		<Notice tone="error"><MessageText text={passkeyError} /></Notice>
	{/if}
	{#if waiting}
		<p class="text-muted-foreground text-sm" role="status">{t('envset_show_waiting')}</p>
	{/if}
{/snippet}

<PageBody>
	<PageHeader title={request ? copyTitle(request) : t('envcopy_title')} subtitle={t('envcopy_about')} />
	{#if open && request}<ApprovalWho who={copyWho(data, request)} />{/if}
	<div id="copy-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if outcome}
			<Notice tone="info">{outcome}</Notice>
		{/if}
		{#if copied != null}
			<Notice tone="success">{t('envcopy_copied', { count: copied })}</Notice>
			{#if request}
				<p class="text-sm">
					<a class="inline-flex min-h-11 items-center underline underline-offset-3 wrap-anywhere" href="/projects/{request.to.project_id}?tab=settings#env-sets">{t('envcopy_open_target', { set: request.to.set, project: request.to.project_name })}</a>
				</p>
			{/if}
		{:else if declined}
			<Notice tone="info">{t(COPY_TEXT.declinedNow)}</Notice>
		{/if}
	</div>

	{#if open && request}
		<dl class="mt-4 grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
			{#each [{ label: t('envcopy_from'), place: request.from }, { label: t('envcopy_to'), place: request.to }] as row (row.place.project_id)}
				<dt class="text-muted-foreground">{row.label}</dt>
				<dd class="wrap-anywhere">{t('envcopy_place', { project: row.place.project_name, set: row.place.set })}</dd>
			{/each}
			<dt class="text-muted-foreground">{t('invite_expires')}</dt>
			<dd><LocalTime iso={request.expires_at} /></dd>
		</dl>
		{#if request.reason !== ''}
			<section class="mt-4" aria-labelledby="copy-reason-label">
				<h2 id="copy-reason-label" class="text-sm font-medium">{t('req_agent_note')}</h2>
				<!-- Plain text: Svelte escapes it, and it is never a link. -->
				<p class="text-muted-foreground mt-1 text-sm break-words whitespace-pre-wrap">{request.reason}</p>
			</section>
		{/if}

		<!-- What Approve still needs, above the list: the kit's rule for an action (its guard checks it). -->
		{#if need === 'add'}
			<div class="mt-6 grid justify-items-start gap-2">
				<p class="text-sm">{t('envcopy_needs_passkey')}</p>
				<Button type="button" variant="outline" disabled={busy} onclick={addPasskey}>{t('passkey_add')}</Button>
				{@render ceremonyState()}
			</div>
		{:else if need === 'unsupported'}
			<div class="mt-6"><Notice tone="error">{passkeyUnsupported()}</Notice></div>
		{/if}

		<ul class="mt-6 grid" aria-label={t('envcopy_keys')}>
			{#each request.keys as key (key.to)}
				{@const blocked = blockedText(key, request)}
				<li class="grid min-w-0 border-b py-1 text-sm">
					<!-- The whole label row is the tap target: at least 44 px tall on a phone. -->
					<Label class="flex min-h-11 items-center gap-2">
						<Checkbox
							checked={posted.includes(key.to)}
							disabled={!key.can_copy || busy}
							aria-describedby={blocked ? `copy-blocked-${key.to}` : undefined}
							onCheckedChange={(value) => (unticked[key.to] = value !== true)}
						/>
						<span class="grid min-w-0 gap-1 leading-snug">
							<span class="font-mono break-all" translate="no">{key.from}</span>
							{#if key.to !== key.from}<span class="text-muted-foreground font-normal break-all">{t('envcopy_saved_as', { key: key.to })}</span>{/if}
						</span>
					</Label>
					{#if blocked}<p id="copy-blocked-{key.to}" class="text-muted-foreground pb-2 pl-6 wrap-anywhere">{blocked}</p>{/if}
				</li>
			{/each}
		</ul>

		<div class="mt-6 grid gap-4">
			<p class="text-muted-foreground text-sm">{t(COPY_TEXT.safety)}</p>
			{#if need === 'check'}
				<p class="text-muted-foreground text-sm">{t('envcopy_asks_passkey')}</p>
			{/if}
			{#if need !== 'add'}{@render ceremonyState()}{/if}
			<div class="flex flex-wrap gap-2">
				<form method="POST" action="?/approve" use:enhance={approve}>
					{#each posted as name (name)}
						<Input type="hidden" name="key" value={name} />
					{/each}
					<Button id="copy-approve" type="submit" disabled={busy || posted.length === 0 || (need !== 'none' && need !== 'check')}>{t('device_approve')}</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance={decline}>
					<Button type="submit" variant="outline" disabled={busy}>{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
