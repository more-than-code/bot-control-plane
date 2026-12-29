<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { t } from '$lib/i18n';
	import { FILE_PAGE, setOnHost, type ServerSettings } from '$lib/owner-settings';

	/** What the server's file decides: what is on, and the way to the settings in it (docs/spec-where-settings-belong.md). */
	let { list }: { list: ServerSettings } = $props();
	const name = $derived(t('srvset_file'));
</script>

<section id="server-file" class="grid gap-6" aria-labelledby="server-file-title">
	<h2 id="server-file-title" class="text-base font-medium">{t('srvset_on_server')}</h2>
	<section id="features" class="grid gap-2">
		<h3 class="text-sm font-medium">{t('srvset_features')}</h3>
		<ul class="grid gap-x-8 gap-y-2 text-sm sm:grid-cols-2 lg:grid-cols-3">
			{#each list.features as feature (feature.id)}
				<li class="flex items-center justify-between gap-3">
					<span>{t(`srvset_feature_${feature.id}`)}</span>
					<Badge variant="outline" tone={feature.on ? 'success' : 'neutral'}>{t(feature.on ? 'common_on' : 'common_off')}</Badge>
				</li>
			{/each}
		</ul>
	</section>
	<div id="file" class="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 border-y py-3">
		<div class="grid min-w-0 flex-1 basis-72 gap-1 text-sm">
			<h3 class="font-medium">{name}</h3>
			<p>{t('srvset_file_state', { count: setOnHost(list) })}</p>
		</div>
		<Button href={FILE_PAGE} variant="outline" class="max-sm:min-h-11" aria-label={t('srvkeys_set_label', { action: t('srvset_file_view'), name })}>{t('srvset_file_view')}</Button>
	</div>
</section>
