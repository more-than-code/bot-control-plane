<script lang="ts">
	import { enhance } from '$lib/forms';
	import { tick, untrack } from 'svelte';
	import Eye from '@lucide/svelte/icons/eye';
	import EyeOff from '@lucide/svelte/icons/eye-off';
	import ApprovalGlance from '$lib/components/ApprovalGlance.svelte';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t, type TextKey } from '$lib/i18n';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { ApprovalClaim, ApprovalEffects, ApprovalMore, ApprovalView } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import ValueSourceFields from '$lib/components/ValueSourceFields.svelte';
	import { actImpact, valueEffects } from '$lib/approval-pages';
	import { valueWho } from '$lib/approval-who';
	import type { GenerateKind } from '$lib/env-generate';
	import { FILL_TEXT, fillSubject, lineBreakCheck, type FillSource } from '$lib/fill-request';
	import { savedValueHref } from '$lib/saved-value-link';
	import EnvRevealDialog from '../../projects/[id]/EnvRevealDialog.svelte';
	import { PASSWORD_MANAGER_IGNORE, secretInput, supportsTextMask } from '$lib/secret-input';

	// A masked secret is a CSS-masked text input where the browser can, so no "save password?" prompt ($lib/secret-input).
	let canMask = $state(false);
	$effect(() => {
		canMask = supportsTextMask();
	});

	let { data, form } = $props();

	// api-v1 v1.78: a request that asks for a generated value opens on Generate with the agent's kind.
	const asked = untrack(() => data.request?.generate ?? null);
	let source = $state<FillSource>(asked ? 'generate' : 'value');
	let kind = $state<GenerateKind>(asked?.kind ?? 'password');
	// The agent's password length holds only while its kind is kept.
	const askedLength = $derived(asked?.length != null && kind === asked.kind ? asked.length : undefined);
	let shown = $state(false);
	// Pasted or dropped text with line breaks: stopped before it reaches the field, so nothing broken is posted (api-v1 v1.39 item 3).
	let lineBreak = $state(false);
	const valueInput = $derived(secretInput(!shown, canMask));
	// The key whose generated value the show-once dialog shows, or null.
	let revealKey = $state<string | null>(null);
	let revealDone = $state(false);

	const request = $derived(data.request);
	// A private set (`@<entry>`, api-v1 v1.33 item 6) is named by its entry.
	const subject = $derived(request ? fillSubject(request.set, request.entry) : null);
	// api-v1 v1.128: the value is saved as readable text. The page says who can read it, and hides nothing while typing.
	const plain = $derived(request?.plain === true);
	// A rotation (api-v1 v1.33 item 3): the key already has a value that this save replaces.
	const replacing = $derived(request?.replace === true && data.view === 'form');
	const about = $derived<TextKey>(plain ? (replacing ? 'fill_plain_about_replace' : 'fill_plain_about') : replacing ? 'fill_about_replace' : 'fill_about');
	const saved = $derived(form != null && 'saved' in form && form.saved === true);
	// Where the value is now: right after the save, and when a used link is opened again.
	const savedHref = $derived(request && (saved || request.state === 'filled') ? savedValueHref(request) : null);
	const generated = $derived(saved && form != null && 'revealPending' in form && form.revealPending === true);
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message);
	// A save or decline the API refused for good (used, expired, not found): the form goes, the message stays.
	const closed = $derived(form != null && 'closed' in form && form.closed === true);
	// After a save or decline the reload says the request is used; the outcome notice replaces that.
	const problem = $derived(data.view === 'form' || data.view === 'error' || saved || declined || closed ? null : t(FILL_TEXT[data.view]));
	const showForm = $derived(data.view === 'form' && request != null && !saved && !declined && !closed);

	// A generated value opens the show-once dialog once, right after the save.
	$effect(() => {
		if (generated && request && !revealDone && revealKey == null) revealKey = request.key;
	});

	/** Move focus to the outcome, so a screen reader hears it and the next Tab starts there. */
	async function focusResult() {
		await tick();
		document.getElementById('fill-result')?.focus();
	}

	// A typed save, a decline or a refusal: focus the outcome. A generated save waits for the dialog.
	$effect(() => {
		if ((saved && !generated) || declined || closed) void focusResult();
	});

	/** A one-line input drops line breaks from inserted text; stop such a paste or drop and say why instead. */
	function onValueInsert(event: Event, text: string | undefined) {
		lineBreak = lineBreakCheck(text).block;
		if (lineBreak) event.preventDefault();
	}

	/** Switching the value source remounts the field, so a stale line-break error is dropped. */
	function onSource(next: FillSource) {
		source = next;
		lineBreak = false;
	}

	function afterReveal() {
		revealKey = null;
		revealDone = true;
		void focusResult();
	}
</script>

<svelte:head>
	<title>{t(plain ? 'fill_plain_title' : 'fill_title')} · Deploybot</title>
</svelte:head>

{#snippet facts(request: NonNullable<typeof data.request>)}
	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
		<dt class="text-muted-foreground">{subject ? t(subject.label) : ''}</dt>
		<dd class="min-w-0">
			<span class="font-mono break-all" data-fill-subject>{subject?.name}</span>
			{#if subject}<p class="text-muted-foreground" data-fill-place>{t(subject.place)}</p>{/if}
		</dd>
		<dt class="text-muted-foreground">{t('editor_key')}</dt>
		<dd class="font-mono break-all">{request.key}</dd>
		<ApprovalMore>
			<dt class="text-muted-foreground">{t('invite_expires')}</dt>
			<dd><LocalTime iso={request.expires_at} /></dd>
		</ApprovalMore>
	</dl>
{/snippet}

<PageBody>
	<PageHeader
		title={replacing && request ? t('fill_title_replace', { key: request.key }) : t(plain ? 'fill_plain_title' : 'fill_title')}
		subtitle={t(about)}
	/>
	<div id="fill-result" tabindex="-1" class="grid gap-2 has-[>*]:mt-4 outline-none">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if problem}
			<Notice tone="info">{problem}</Notice>
		{/if}
		{#if saved}
			<Notice tone="success">{request && subject ? t(subject.saved, { key: request.key, name: subject.name }) : t(FILL_TEXT.saved)}</Notice>
		{:else if declined}
			<Notice tone="info">{t(FILL_TEXT.declined)}</Notice>
		{/if}
		{#if savedHref && subject}
			<a class={buttonVariants({ variant: 'outline', class: 'h-auto min-h-11 w-fit max-w-full whitespace-normal wrap-anywhere' })} href={savedHref} data-saved-link>{t(subject.view, { name: subject.name })}</a>
		{/if}
	</div>

	{#if showForm && request}
		{@const impact = actImpact(plain ? 'plain' : 'value')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={valueWho(data, request)} />
			{@render facts(request)}
			<ApprovalEffects title={t('appr_does_save')} effects={valueEffects(request)} />
			<ApprovalClaim text={request.reason} />
		</ApprovalView>
	{:else if request && data.view === 'form' && !closed}
		<div class="mt-4 grid gap-6">
			{@render facts(request)}
			<ApprovalClaim text={request.reason} />
		</div>
	{/if}

	{#if showForm && request}
		<form method="POST" action="?/save" class="mt-6 grid gap-4" use:enhance>
			{#if plain}
				<div data-plain-notice>
					<Notice tone="warning">
						<div class="grid gap-1 whitespace-normal">
							<p class="font-medium">{t('fill_plain_notice')}</p>
							<p>{subject && request.set === '' ? t('fill_plain_readers_entry', { name: subject.name }) : t('fill_plain_readers_set')}</p>
							<p>{t('fill_plain_not_secret')}</p>
						</div>
					</Notice>
				</div>
				<Input type="hidden" name="plain" value="1" />
			{:else}
				<p class="text-muted-foreground text-sm">{t(FILL_TEXT.safety)}</p>
			{/if}
			{#if asked}
				<p class="text-sm" data-generate-asked>{t(FILL_TEXT.generateAsked)}</p>
			{/if}
			{#if replacing}
				<p class="text-sm font-medium" data-replace-note>{t(FILL_TEXT.replaceNote)}</p>
			{/if}
			<Input type="hidden" name="source" value={source} />
			{#if !plain}
				<ValueSourceFields
					idOf={(part) => `fill-${part}`}
					{source}
					{kind}
					{onSource}
					onKind={(next) => (kind = next)}
					typeLabel={t('fill_type_or_paste')}
					kindAdvanced={asked != null}
					passwordLength={askedLength}
				/>
			{/if}
			{#if source === 'generate'}
				<Input type="hidden" name="kind" value={kind} />
				{#if askedLength != null}
					<Input type="hidden" name="length" value={String(askedLength)} />
				{/if}
			{:else}
				<div class="grid gap-1.5">
					<Label for="fill-value">{t('envset_new_value', { key: request.key })}</Label>
					<div class="flex min-w-0 items-center gap-2">
						<Input
							id="fill-value"
							name="value"
							type={plain ? 'text' : valueInput.type}
							autocomplete={plain ? 'off' : valueInput.autocomplete}
							spellcheck="false"
							required
							class="min-w-0 flex-1 font-mono {plain ? '' : valueInput.maskClass}"
							aria-describedby={lineBreak ? 'fill-value-hint fill-value-error' : 'fill-value-hint'}
							aria-invalid={lineBreak || undefined}
							onpaste={(event) => onValueInsert(event, event.clipboardData?.getData('text'))}
							ondrop={(event) => onValueInsert(event, event.dataTransfer?.getData('text'))}
							oninput={() => (lineBreak = false)}
							{...PASSWORD_MANAGER_IGNORE}
						/>
						{#if !plain}
							<Button
								type="button"
								variant="outline"
								size="icon"
								aria-label={t('fill_show_value')}
								aria-pressed={shown}
								onclick={() => (shown = !shown)}
							>
								{#if shown}<EyeOff />{:else}<Eye />{/if}
							</Button>
						{/if}
					</div>
					<p id="fill-value-hint" class="text-muted-foreground text-sm">{t(FILL_TEXT.lineBreakHint)}</p>
					{#if lineBreak}
						<div id="fill-value-error"><Notice tone="error">{t(FILL_TEXT.lineBreak)}</Notice></div>
					{/if}
				</div>
			{/if}
			<div class="flex flex-wrap gap-2">
				<Button type="submit">{t(replacing ? 'fill_replace_button' : plain ? 'fill_plain_save' : 'common_save')}</Button>
				<!-- Submits the empty decline form below, so a typed value is never posted with a decline. -->
				<Button type="submit" variant="outline" form="fill-decline">{t('req_decline')}</Button>
			</div>
		</form>
		<form id="fill-decline" method="POST" action="?/decline" use:enhance></form>
	{/if}

	{#if request && generated}
		<EnvRevealDialog setName={request.set} {revealKey} action="?/reveal" onClose={afterReveal} note={t(FILL_TEXT.copyOnce)} />
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
