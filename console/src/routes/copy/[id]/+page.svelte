<script lang="ts">
	import { applyAction, enhance } from '$lib/forms';
	import { invalidateAll } from '$app/navigation';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { onMount, tick } from 'svelte';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalStory, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { actImpact, copyEffects, requestStory } from '$lib/approval-pages';
	import { copyWho } from '$lib/approval-who';
	import type { SetupStatus } from '$lib/setup-story';
	import { blockedText, COPY_TEXT, copyTitle } from '$lib/copy-request';
	import { t } from '$lib/i18n';
	import { passkeyUnsupported } from '$lib/passkey';
	import { PasskeyStep } from '$lib/passkey-step.svelte';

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

	const status = $derived<SetupStatus | null>(
		copied != null ? 'approved' : declined ? 'declined' : open ? 'pending' : data.view === 'approved' || data.view === 'declined' || data.view === 'expired' ? data.view : null
	);
	const count = $derived(open ? posted.length : (copied ?? (request?.keys ?? []).filter((key) => key.state === 'copied').length));
	const story = $derived(status && request ? requestStory(status, t('appr_story_copy', { count }), t('appr_story_use'), request.reason) : null);

	// The passkey check before Approve, as Show value does it.
	const step = new PasskeyStep();
	const need = $derived(step.need);
	let sending = $state(false);
	const busy = $derived(step.waiting || sending);

	onMount(() => {
		if (open) void step.start();
	});

	async function addPasskey() {
		if (!busy && (await step.add())) {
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
			if (answer?.stepUp) step.again();
			if (result.type === 'success' || answer?.stale) await invalidateAll();
			await tick();
			document.getElementById('copy-result')?.focus();
		};

	const approve: SubmitFunction = async ({ cancel }) => {
		if (busy || !(await step.pass())) return cancel();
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
	{#if step.error}
		<Notice tone="error"><MessageText text={step.error} /></Notice>
	{/if}
	{#if step.waiting}
		<p class="text-muted-foreground text-sm" role="status">{t('envset_show_waiting')}</p>
	{/if}
{/snippet}

<PageBody>
	<PageHeader title={request ? copyTitle(request) : t('envcopy_title')} subtitle={t('envcopy_about')} />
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

	{#if story && status && !open}<ApprovalStory class="mt-4" {story} {status} />{/if}

	{#if open && request}
		{@const impact = actImpact('copy')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={copyWho(data, request)} {story} />
			<ApprovalEffects title={t('appr_does')} effects={copyEffects(request, posted.length)} />
			<!-- The rows name both places. -->
			<ApprovalMore>
				<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
					{#each [{ label: t('envcopy_from'), place: request.from }, { label: t('envcopy_to'), place: request.to }] as row (row.place.project_id)}
						<dt class="text-muted-foreground">{row.label}</dt>
						<dd class="wrap-anywhere">{t('envcopy_place', { project: row.place.project_name, set: row.place.set })}</dd>
					{/each}
					<dt class="text-muted-foreground">{t('invite_expires')}</dt>
					<dd><LocalTime iso={request.expires_at} /></dd>
				</dl>
			</ApprovalMore>
			<ApprovalClaim text={request.reason} />
		</ApprovalView>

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
					<Button id="copy-approve" type="submit" disabled={busy || posted.length === 0 || !step.ready}>{posted.length === 0 ? t('device_approve') : t('appr_copy_button', { count: posted.length })}</Button>
				</form>
				<form method="POST" action="?/decline" use:enhance={decline}>
					<Button type="submit" variant="outline" disabled={busy}>{t('req_decline')}</Button>
				</form>
			</div>
		</div>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
