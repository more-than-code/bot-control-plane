<script lang="ts">
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { t } from '$lib/i18n';

	/** Who can read a plain value: `entry` is the entry whose own `env` gets it, '' for a shared env set. */
	let { entry }: { entry: string } = $props();
</script>

<div data-plain-notice>
	<Notice tone="warning">
		<div class="grid gap-1 whitespace-normal">
			<p class="font-medium">{t('fill_plain_notice')}</p>
			<p>{entry !== '' ? t('fill_plain_readers_entry', { name: entry }) : t('fill_plain_readers_set')}</p>
			<p>{t('fill_plain_not_secret')}</p>
		</div>
	</Notice>
</div>
