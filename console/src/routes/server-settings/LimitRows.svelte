<script lang="ts">
	import { Button } from '@more-than-code/product-kit-web/button';
	import { t } from '$lib/i18n';
	import { limitState } from '$lib/limit-words';
	import { SECTIONS, sectionHref, sectionName, type ServerSettings } from '$lib/owner-settings';

	/** What each part of the server may use now, with the way to its limits (docs/spec-settings-sections.md, Rev 4). */
	let { list }: { list: ServerSettings } = $props();
</script>

<section id="limits" class="grid gap-2" aria-labelledby="limits-title">
	<h2 id="limits-title" class="text-base font-medium">{t('srvlimits_counts')}</h2>
	<ul class="divide-y border-y">
		{#each SECTIONS as id (id)}
			{@const name = t(sectionName(id))}
			<li id="limit-{id}" class="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 py-3">
				<div class="grid min-w-0 flex-1 basis-72 gap-1 text-sm">
					<h3 class="font-medium">{name}</h3>
					<p>{limitState(list, id)}</p>
				</div>
				<Button href={sectionHref(id)} variant="outline" class="max-sm:min-h-11" aria-label={t('srvkeys_set_label', { action: t('srvlimits_open'), name })}>{t('srvlimits_open')}</Button>
			</li>
		{/each}
	</ul>
</section>
