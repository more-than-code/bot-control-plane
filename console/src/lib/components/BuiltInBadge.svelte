<script lang="ts">
	import { BUILT_IN_KIND } from '$lib/built-in';
	import { t } from '$lib/i18n';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import * as Tooltip from '@more-than-code/product-kit-web/tooltip';

	/** The kind label of Deploybot's own services, with the same tooltip a catalog entry's kind has. */
	const label = $derived(t('builtin_kind'));
	const tip = $derived(t('builtin_kind_tip'));
</script>

<Tooltip.Provider>
	<Tooltip.Root>
		<Tooltip.Trigger>
			{#snippet child({ props })}
				<span {...props} title={tip} data-kind={BUILT_IN_KIND}>
					<Badge variant="outline"><span aria-hidden="true">{label}</span><span class="sr-only">{t('catalog_kind_help', { label, tip })}</span></Badge>
				</span>
			{/snippet}
		</Tooltip.Trigger>
		<Tooltip.Content>{tip}</Tooltip.Content>
	</Tooltip.Root>
</Tooltip.Provider>
