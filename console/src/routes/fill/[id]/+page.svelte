<script lang="ts">
	import { enhance } from '$lib/forms';
	import { tick, untrack } from 'svelte';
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
	import FillInput from '$lib/components/FillInput.svelte';
	import FillPlainNotice from '$lib/components/FillPlainNotice.svelte';
	import FillValueBlock from '$lib/components/FillValueBlock.svelte';
	import ValueSourceFields from '$lib/components/ValueSourceFields.svelte';
	import { actImpact, valueEffects, valuesEffects, valuesImpact } from '$lib/approval-pages';
	import { valueWho } from '$lib/approval-who';
	import type { GenerateKind } from '$lib/env-generate';
	import { joinNames } from '$lib/env-precedence';
	import { FILL_TEXT, fillSubject, type FillSource } from '$lib/fill-request';
	import { savedValueHref } from '$lib/saved-value-link';
	import EnvRevealDialog from '../../projects/[id]/EnvRevealDialog.svelte';

	let { data, form } = $props();

	// api-v1 v1.78: a request that asks for a generated value opens on Generate with the agent's kind.
	const asked = untrack(() => data.request?.generate ?? null);
	let source = $state<FillSource>(asked ? 'generate' : 'value');
	let kind = $state<GenerateKind>(asked?.kind ?? 'password');
	// The agent's password length holds only while its kind is kept.
	const askedLength = $derived(asked?.length != null && kind === asked.kind ? asked.length : undefined);
	// The key whose generated value the show-once dialog shows, or null.
	let revealKey = $state<string | null>(null);
	// How many generated values the dialog has shown; several (api-v1 v1.147) are shown one after another.
	let revealed = $state(0);

	const request = $derived(data.request);
	// One link may ask for several values (api-v1 v1.147); one keeps the page it always had.
	const count = $derived(request?.values.length ?? 1);
	const several = $derived(count > 1);
	const keys = $derived(joinNames(request?.values.map((value) => value.key) ?? []));
	// A private set (`@<entry>`, api-v1 v1.33 item 6) is named by its entry.
	const subject = $derived(request ? fillSubject(request.set, request.entry) : null);
	// api-v1 v1.128: the value is saved as readable text. The page says who can read it, and hides nothing while typing.
	const plain = $derived(request?.plain === true);
	// A rotation (api-v1 v1.33 item 3): the key already has a value that this save replaces.
	const replacing = $derived(request?.replace === true && data.view === 'form');
	const about = $derived<TextKey>(several ? 'fill_about_values' : plain ? (replacing ? 'fill_plain_about_replace' : 'fill_plain_about') : replacing ? 'fill_about_replace' : 'fill_about');
	const saved = $derived(form != null && 'saved' in form && form.saved === true);
	// Where the value is now: right after the save, and when a used link is opened again.
	const savedHref = $derived(request && (saved || request.state === 'filled') ? savedValueHref({ ...request, key: request.values[0].key }) : null);
	/** The generated values to show once, right after the save. */
	const revealKeys = $derived.by<string[]>(() => {
		if (!saved || !request || form == null) return [];
		if ('revealKeys' in form && Array.isArray(form.revealKeys)) return form.revealKeys;
		return 'revealPending' in form && form.revealPending === true ? [request.key] : [];
	});
	const generated = $derived(revealKeys.length > 0);
	// The fields a refused save marks, with the text of each.
	const fields = $derived(form != null && 'fields' in form ? (form.fields as Record<string, string>) : {});
	const declined = $derived(form != null && 'declined' in form && form.declined === true);
	const message = $derived(form != null && 'message' in form && typeof form.message === 'string' ? form.message : data.message);
	// A save or decline the API refused for good (used, expired, not found): the form goes, the message stays.
	const closed = $derived(form != null && 'closed' in form && form.closed === true);
	// After a save or decline the reload says the request is used; the outcome notice replaces that.
	const problem = $derived(data.view === 'form' || data.view === 'error' || saved || declined || closed ? null : t(FILL_TEXT[data.view]));
	const showForm = $derived(data.view === 'form' && request != null && !saved && !declined && !closed);

	// A generated value opens the show-once dialog once, right after the save.
	$effect(() => {
		if (revealed === 0 && generated) revealKey = revealKeys[0];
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

	// A refusal at a field: focus the first one, whose text then follows its name.
	$effect(() => {
		const first = request?.values.find((value) => value.key in fields)?.key;
		if (first) void tick().then(() => document.getElementById(`fill-${first}`)?.focus());
	});

	async function afterReveal() {
		revealKey = null;
		revealed += 1;
		// The dialog closes first, so the next value opens it anew.
		await tick();
		if (revealed < revealKeys.length) revealKey = revealKeys[revealed];
		else void focusResult();
	}
</script>

<svelte:head>
	<title>{several ? t('fill_title_values', { count }) : t(plain ? 'fill_plain_title' : 'fill_title')} · Deploybot</title>
</svelte:head>

{#snippet facts(request: NonNullable<typeof data.request>)}
	<dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm">
		<dt class="text-muted-foreground">{subject ? t(subject.label) : ''}</dt>
		<dd class="min-w-0">
			<span class="font-mono break-all" data-fill-subject>{subject?.name}</span>
			{#if subject}<p class="text-muted-foreground" data-fill-place>{t(several ? subject.several.place : subject.place)}</p>{/if}
		</dd>
		{#if !several || !showForm}
			<dt class="text-muted-foreground">{t('editor_key')}</dt>
			<dd class="font-mono break-all">{keys}</dd>
		{/if}
		<ApprovalMore>
			<dt class="text-muted-foreground">{t('invite_expires')}</dt>
			<dd><LocalTime iso={request.expires_at} /></dd>
		</ApprovalMore>
	</dl>
{/snippet}

{#snippet buttons(save: string)}
	<div class="flex flex-wrap gap-2">
		<Button type="submit">{save}</Button>
		<!-- Submits the empty decline form below, so a typed value is never posted with a decline. -->
		<Button type="submit" variant="outline" form="fill-decline">{t('req_decline')}</Button>
	</div>
{/snippet}

<PageBody>
	<PageHeader
		title={several ? t('fill_title_values', { count }) : replacing && request ? t('fill_title_replace', { key: request.key }) : t(plain ? 'fill_plain_title' : 'fill_title')}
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
			<Notice tone="success">
				{#if !request || !subject}
					{t(FILL_TEXT.saved)}
				{:else if several}
					<span class="wrap-anywhere">{t(subject.several.saved, { count, keys, name: subject.name })}</span>
				{:else}
					<span class="wrap-anywhere">{t(subject.saved, { key: request.key, name: subject.name })}</span>
				{/if}
			</Notice>
		{:else if declined}
			<Notice tone="info">{t(FILL_TEXT.declined)}</Notice>
		{/if}
		{#if savedHref && subject}
			<a class={buttonVariants({ variant: 'outline', class: 'h-auto min-h-11 w-fit max-w-full whitespace-normal wrap-anywhere' })} href={savedHref} data-saved-link>{t(several ? subject.several.view : subject.view, { name: subject.name })}</a>
		{/if}
	</div>

	{#if showForm && request}
		{@const impact = several ? valuesImpact(request.values) : actImpact(plain ? 'plain' : 'value')}
		<ApprovalView class="mt-4" {impact}>
			<ApprovalGlance {impact} who={valueWho(data, request)} />
			{@render facts(request)}
			<ApprovalEffects title={t('appr_does_save')} effects={several ? valuesEffects(request) : valueEffects(request)} />
			<ApprovalClaim text={request.reason} />
		</ApprovalView>
	{:else if request && data.view === 'form' && !closed}
		<div class="mt-4 grid gap-6">
			{@render facts(request)}
			<ApprovalClaim text={request.reason} />
		</div>
	{/if}

	{#if showForm && request && several}
		<form method="POST" action="?/save" class="mt-6 grid min-w-0 gap-4" use:enhance>
			{#if request.values.some((value) => !value.plain)}
				<p class="text-muted-foreground text-sm">{t('fill_safety_values')}</p>
			{/if}
			{#each request.values as value (value.key)}
				<FillValueBlock {value} entry={request.set === '' ? request.entry : ''} error={fields[value.key] ?? null} />
			{/each}
			{@render buttons(t('fill_save_values', { count }))}
		</form>
	{:else if showForm && request}
		<form method="POST" action="?/save" class="mt-6 grid gap-4" use:enhance>
			{#if plain}
				<FillPlainNotice entry={request.set === '' ? request.entry : ''} />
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
					onSource={(next) => (source = next)}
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
				<FillInput id="fill-value" name="value" label={t('envset_new_value', { key: request.key })} {plain} />
			{/if}
			{@render buttons(t(replacing ? 'fill_replace_button' : plain ? 'fill_plain_save' : 'common_save'))}
		</form>
	{/if}
	{#if showForm}
		<form id="fill-decline" method="POST" action="?/decline" use:enhance></form>
	{/if}

	{#if request && generated}
		<EnvRevealDialog setName={request.set} {revealKey} action="?/reveal" onClose={afterReveal} note={t(FILL_TEXT.copyOnce)} />
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
