<script lang="ts">
	import Eye from '@lucide/svelte/icons/eye';
	import EyeOff from '@lucide/svelte/icons/eye-off';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import MessageText from '$lib/components/MessageText.svelte';
	import { FILL_TEXT, lineBreakCheck } from '$lib/fill-request';
	import { t } from '$lib/i18n';
	import { PASSWORD_MANAGER_IGNORE, secretInput, supportsTextMask } from '$lib/secret-input';

	/** The field for one value on the fill page: masked with Show for a secret, open for a plain value. */
	let {
		id,
		name,
		label,
		labelHidden = false,
		plain,
		error = null
	}: {
		id: string;
		name: string;
		label: string;
		/** The block around the field already shows the key. */
		labelHidden?: boolean;
		plain: boolean;
		/** Why the last save was refused at this field: '' marks it only, null is no refusal. */
		error?: string | null;
	} = $props();

	// A masked secret is a CSS-masked text input where the browser can, so no "save password?" prompt ($lib/secret-input).
	let canMask = $state(false);
	$effect(() => {
		canMask = supportsTextMask();
	});
	let shown = $state(false);
	// Pasted or dropped text with line breaks: stopped before it reaches the field, so nothing broken is posted (api-v1 v1.39 item 3).
	let lineBreak = $state(false);
	const input = $derived(secretInput(!shown, canMask));
	const problem = $derived(lineBreak ? t(FILL_TEXT.lineBreak) : error || null);

	/** A one-line input drops line breaks from inserted text; stop such a paste or drop and say why instead. */
	function onInsert(event: Event, text: string | undefined) {
		lineBreak = lineBreakCheck(text).block;
		if (lineBreak) event.preventDefault();
	}
</script>

<div class="grid min-w-0 gap-1.5">
	<Label for={id} class={labelHidden ? 'sr-only' : 'wrap-anywhere'}>{label}</Label>
	<div class="flex min-w-0 items-center gap-2">
		<Input
			{id}
			{name}
			type={plain ? 'text' : input.type}
			autocomplete={plain ? 'off' : input.autocomplete}
			spellcheck="false"
			required
			class="min-w-0 flex-1 font-mono {plain ? '' : input.maskClass}"
			aria-describedby={problem ? `${id}-hint ${id}-error` : `${id}-hint`}
			aria-invalid={lineBreak || error != null || undefined}
			onpaste={(event) => onInsert(event, event.clipboardData?.getData('text'))}
			ondrop={(event) => onInsert(event, event.dataTransfer?.getData('text'))}
			oninput={() => (lineBreak = false)}
			{...PASSWORD_MANAGER_IGNORE}
		/>
		{#if !plain}
			<Button type="button" variant="outline" size="icon" aria-label={t('fill_show_value')} aria-pressed={shown} onclick={() => (shown = !shown)}>
				{#if shown}<EyeOff />{:else}<Eye />{/if}
			</Button>
		{/if}
	</div>
	<p id="{id}-hint" class="text-muted-foreground text-sm">{t(FILL_TEXT.lineBreakHint)}</p>
	{#if problem}
		<div id="{id}-error"><Notice tone="error"><MessageText text={problem} /></Notice></div>
	{/if}
</div>
