<script lang="ts">
	import { enhance } from '$lib/forms';
	import { tick } from 'svelte';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Textarea } from '@more-than-code/product-kit-web/textarea';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Checkbox } from '@more-than-code/product-kit-web/checkbox';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import {
		encodeBase64Utf8,
		FILE_FILL_TEXT,
		NO_PICK,
		pickOutcome,
		readLocalTextFile,
		secretEditable,
		secretFlag,
		submitOnce,
		type PickState
	} from '$lib/file-request';
	import { actImpact, fileEffects } from '$lib/approval-pages';
	import { fileWho } from '$lib/approval-who';

	let { data, form } = $props();

	// Typed or pasted content lives only in this textarea and the one POST to ?/save. It stays after a
	// failed save (it is the person's own file) and is cleared once the form goes.
	let content = $state('');
	// A picked file: its exact text, shown read-only and posted as base64 (content_b64), never as the
	// textarea's value, which a browser sends with CRLF line breaks. Null `picked` is paste mode.
	let pick = $state<PickState>(NO_PICK);
	let pickInput = $state<HTMLInputElement | null>(null);
	// The person may make a plain request secret, never the other way (api-v1 v1.30 item 5).
	let ticked = $state(false);
	// A save or decline in flight: both buttons are disabled and a second submit is cancelled.
	let submitting = $state(false);
	const once = submitOnce(
		() => submitting,
		(pending) => (submitting = pending)
	);

	const request = $derived(data.request);
	const secretFile = $derived(secretFlag(request?.secret === true, ticked));
	const saved = $derived(form != null && 'saved' in form && form.saved === true);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const saveError = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : null);
	const message = $derived(saveError ?? data.message);
	// A save or decline the API refused for good (used, expired, not found): the form goes.
	const closed = $derived(form != null && 'closed' in form && form.closed === true);
	// The file exists by now: the request stays pending, so only Decline is left.
	const exists = $derived(form != null && 'exists' in form && form.exists === true);
	// After a save or decline the reload says the request is used; the outcome notice replaces that.
	const problem = $derived(data.view === 'form' || data.view === 'error' || saved || declined || closed ? null : t(FILE_FILL_TEXT[data.view]));
	const canDecline = $derived(data.view === 'form' && request != null && !saved && !declined && !closed);
	const showForm = $derived(canDecline && !exists);

	$effect(() => {
		if (!showForm) {
			content = '';
			pick = NO_PICK;
		}
	});

	/** Move focus to the outcome, so a screen reader hears it and the next Tab starts there. */
	async function focusResult() {
		await tick();
		document.getElementById('fill-result')?.focus();
	}

	$effect(() => {
		if (saved || declined || closed || exists) void focusResult();
	});

	/** Read a picked file as UTF-8 text. A refused file reads nothing in and returns to paste mode. */
	async function pickFile(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (!file) return;
		pick = pickOutcome(file.name, await readLocalTextFile(file));
		// The file input has no name, so the picked file itself is never posted.
		if (pick.picked == null) input.value = '';
	}

	/** Drop the picked file, return to paste mode and put focus back on the picker. */
	function clearPicked() {
		pick = NO_PICK;
		if (pickInput) {
			pickInput.value = '';
			pickInput.focus();
		}
	}
</script>

<svelte:head>
	<title>{t('filereq_title')} · Deploybot</title>
</svelte:head>

{#snippet facts(request: NonNullable<typeof data.request>)}
	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
		<dt class="text-muted-foreground">{t('req_type_file')}</dt>
		<dd class="font-mono break-all">{request.name}</dd>
		<dt class="text-muted-foreground">{t('value_kind')}</dt>
		<dd>{t(request.secret ? 'filereq_secret_stored' : 'envset_plain')}</dd>
		<ApprovalMore>
			<dt class="text-muted-foreground">{t('invite_expires')}</dt>
			<dd><LocalTime iso={request.expires_at} /></dd>
		</ApprovalMore>
	</dl>
{/snippet}

<PageBody>
	<PageHeader title={t('filereq_title')} subtitle={t('filereq_about')} />
	<div id="fill-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<div id="fill-error">
				<Notice tone="error"><MessageText text={message} /></Notice>
			</div>
		{/if}
		{#if problem}
			<Notice tone="info">{problem}</Notice>
		{/if}
		{#if saved}
			<Notice tone="success">{t(FILE_FILL_TEXT.saved)}</Notice>
		{:else if declined}
			<Notice tone="info">{t(FILE_FILL_TEXT.declined)}</Notice>
		{/if}
	</div>

	{#if canDecline && request}
		{@const impact = actImpact('file')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={fileWho(data, request)} />
			{@render facts(request)}
			{#if showForm}<ApprovalEffects title={t('appr_does_save')} effects={fileEffects(request.name, secretFile)} />{/if}
			<ApprovalClaim text={request.reason} />
		</ApprovalView>
	{:else if request && data.view === 'form' && !closed}
		<div class="mt-4 grid gap-6">
			{@render facts(request)}
			<ApprovalClaim text={request.reason} />
		</div>
	{/if}

	{#if showForm && request}
		<form method="POST" action="?/save" class="mt-6 grid gap-4" use:enhance={once}>
			<p class="text-muted-foreground text-sm">{t(FILE_FILL_TEXT.safety)}</p>
			<div class="grid gap-1.5">
				<Label for="fill-content">{t('filereq_content', { name: request.name })}</Label>
				{#if pick.picked}
					<!-- The picked file, read-only. It is posted byte-exact as content_b64, not as this value. -->
					<Textarea id="fill-content" value={pick.picked.text} readonly rows={10} spellcheck="false" class="field-sizing-fixed font-mono" />
					<Input type="hidden" name="content_b64" value={encodeBase64Utf8(pick.picked.text)} />
				{:else}
					<Textarea
						id="fill-content"
						name="content"
						bind:value={content}
						rows={10}
						spellcheck="false"
						autocomplete="off"
						class="field-sizing-fixed font-mono"
						aria-invalid={saveError ? true : undefined}
						aria-describedby={saveError ? 'fill-error' : undefined}
					/>
				{/if}
			</div>
			<div class="grid gap-1.5">
				<Label for="fill-pick">{t('filereq_pick')}</Label>
				<Input
					id="fill-pick"
					type="file"
					bind:ref={pickInput}
					aria-invalid={pick.error ? true : undefined}
					aria-describedby={pick.error ? 'fill-pick-error' : undefined}
					onchange={pickFile}
				/>
				<!-- Announces the picked file; empty (and hidden) in paste mode. -->
				<p role="status" class="text-muted-foreground text-sm break-all empty:hidden">{#if pick.picked}{t('filereq_using', { name: pick.picked.name })}{/if}</p>
				{#if pick.picked}
					<div>
						<Button type="button" variant="outline" size="sm" onclick={clearPicked}>{t('filereq_clear')}</Button>
					</div>
				{/if}
				{#if pick.error}
					<div id="fill-pick-error">
						<Notice tone="error">{t(pick.error)}</Notice>
					</div>
				{/if}
			</div>
			<Input type="hidden" name="secret" value={secretFile ? '1' : '0'} />
			<Label class="flex items-center gap-2">
				<Checkbox
					id="fill-secret"
					checked={secretFile}
					disabled={!secretEditable(request.secret)}
					aria-describedby={request.secret ? 'fill-secret-note' : undefined}
					onCheckedChange={(value) => (ticked = value === true)}
				/>
				{t('envset_secret')}
			</Label>
			{#if request.secret}
				<p id="fill-secret-note" class="text-muted-foreground text-sm">{t('filereq_secret_note')}</p>
			{/if}
			<div class="flex flex-wrap gap-2">
				<Button type="submit" disabled={submitting}>{t('common_save')}</Button>
				<!-- Submits the empty decline form below, so content is never posted with a decline. -->
				<Button type="submit" variant="outline" form="fill-decline" disabled={submitting}>{t('req_decline')}</Button>
			</div>
		</form>
	{:else if canDecline && exists}
		<!-- The file exists by now and the request is still pending: the person can still close it. -->
		<div class="mt-6">
			<Button type="submit" variant="outline" form="fill-decline" disabled={submitting}>{t('req_decline')}</Button>
		</div>
	{/if}
	{#if canDecline}
		<form id="fill-decline" method="POST" action="?/decline" use:enhance={once}></form>
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
