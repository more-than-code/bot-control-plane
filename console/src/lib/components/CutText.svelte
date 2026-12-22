<script lang="ts">
	import { t } from '$lib/i18n';
	import { tapToOpen } from '@more-than-code/product-kit-web';
	import { cn } from '$lib/utils';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';

	/**
	 * Text that one line cuts with "…" (docs/spec-console-phone.md rule 8: nothing depends on hover). Where
	 * no tooltip can show it (`tapToOpen`: below 640 px, or a screen that cannot hover) a tap shows it in full,
	 * wrapped, with Copy at its right (a button's text cannot be selected on a phone), and again cuts it. Copy is centred on the
	 * text's lines, so on one line its icon sits on the text's line (DD 171g). A tap
	 * opens text that already fits too, because Copy is the point there. The caller's `class` must not hold
	 * `truncate`: the component adds it while the text is closed. On a wide
	 * screen with a mouse it is the plain cut line with the full text in `title`, as before. Extra attributes (a
	 * tooltip trigger's) go on the text.
	 */
	let { value, class: className = '', ...rest }: { value: string; class?: string; [key: string]: unknown } = $props();
	let open = $state(false);
	let failed = $state(false);
</script>

{#if tapToOpen.current}
	<span class={cn('max-w-full min-w-0 flex-wrap items-center gap-x-1', open ? 'flex' : 'inline-flex')} data-cut-text-box>
		<button
			{...rest}
			type="button"
			data-cut-text
			class={cn('block max-w-full min-w-0 text-left', className, open ? 'max-w-full flex-1 break-words whitespace-normal [overflow-wrap:anywhere]' : 'truncate')}
			aria-expanded={open}
			title={open ? undefined : typeof rest.title === 'string' ? rest.title : value}
			onclick={() => (open = !open)}>{value}</button
		>
		{#if open}
			<CopyButton {value} label={t('common_copy')} tip={t('common_copy')} iconOnly onResult={(copied) => (failed = !copied)} />
			{#if failed}<span class="text-muted-foreground basis-full text-sm" role="status">{t('common_copy_failed')}</span>{/if}
		{/if}
	</span>
{:else}
	<span class={cn('block max-w-full min-w-0 truncate', className)} title={value} {...rest}>{value}</span>
{/if}
