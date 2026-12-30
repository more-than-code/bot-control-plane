<script lang="ts">
	import { untrack } from 'svelte';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Input } from '@more-than-code/product-kit-web/input';
	import FillInput from '$lib/components/FillInput.svelte';
	import FillPlainNotice from '$lib/components/FillPlainNotice.svelte';
	import ValueSourceFields from '$lib/components/ValueSourceFields.svelte';
	import type { GenerateKind } from '$lib/env-generate';
	import { FILL_TEXT, fillField, type FillSource, type FillValue } from '$lib/fill-request';
	import { t } from '$lib/i18n';

	/** One value of a request for several (api-v1 v1.147): its name, what kind it is, and its field. */
	let { value, entry, error = null }: { value: FillValue; /** The entry whose own `env` gets a plain value, '' for a shared set. */ entry: string; error?: string | null } = $props();

	const asked = untrack(() => value.generate);
	let source = $state<FillSource>(asked ? 'generate' : 'value');
	let kind = $state<GenerateKind>(asked?.kind ?? 'password');
	// The agent's password length holds only while its kind is kept.
	const askedLength = $derived(asked?.length != null && kind === asked.kind ? asked.length : undefined);
	const { key, plain } = $derived(value);
</script>

<fieldset class="border-border grid min-w-0 gap-3 rounded-lg border p-3" aria-labelledby="fill-{key}-name" data-fill-value={key}>
	<div class="flex min-w-0 flex-wrap items-center gap-2">
		<span id="fill-{key}-name" class="min-w-0 font-mono text-sm font-medium wrap-anywhere">{key}</span>
		<Badge variant="outline" class={plain ? 'text-warning' : ''}>{t(plain ? 'fill_tag_plain' : 'fill_tag_secret')}</Badge>
	</div>
	<Input type="hidden" name="key" value={key} />
	<Input type="hidden" name={fillField('source', key)} value={source} />
	{#if asked}
		<p class="text-sm" data-generate-asked>{t(FILL_TEXT.generateAsked)}</p>
	{/if}
	{#if value.replace}
		<p class="text-sm font-medium" data-replace-note>{t(FILL_TEXT.replaceNote)}</p>
	{/if}
	{#if plain}
		<Input type="hidden" name={fillField('plain', key)} value="1" />
	{:else}
		<ValueSourceFields
			idOf={(part) => `fill-${key}-${part}`}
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
		<Input type="hidden" name={fillField('kind', key)} value={kind} />
		{#if askedLength != null}
			<Input type="hidden" name={fillField('length', key)} value={String(askedLength)} />
		{/if}
	{:else}
		<FillInput id="fill-{key}" name={fillField('value', key)} label={t('envset_new_value', { key })} labelHidden {plain} {error} />
	{/if}
	{#if plain}<FillPlainNotice {entry} />{/if}
</fieldset>
