<script lang="ts">
	import type { DockerCheckView } from '$lib/api-types';
	import { t, textParts } from '$lib/i18n';
	import { catalogEntryHref, dockerCheckTimings, formatArgv } from '$lib/health-checks';

	let {
		dockerCheck = null,
		catalogEntry = null,
		onNavigate
	}: {
		/** Null when the catalog could not be read or the entry is not visible. */
		dockerCheck?: DockerCheckView;
		/** Set only for a row of this project. */
		catalogEntry?: string | null;
		/** Runs before the link navigates, so the dialog closes first. */
		onNavigate?: () => void;
	} = $props();
</script>

{#if dockerCheck != null || catalogEntry}
<div class="grid gap-1 text-sm">
	{#if dockerCheck === 'image-default'}
		<p>{t('copy_docker_default')}</p>
	{:else if dockerCheck != null}
		<p>
			{#each textParts('copy_docker_runs') as part, index (index)}{#if part.name === 'command'}<code class="font-mono break-all">{formatArgv(dockerCheck.test)}</code>{:else if part.name === 'timings'}<span class="whitespace-nowrap">{dockerCheckTimings(dockerCheck)}</span>{:else}{part.text}{/if}{/each}
		</p>
	{/if}
	{#if catalogEntry}
		<p>
			<a
				class="text-primary underline underline-offset-4"
				href={catalogEntryHref(catalogEntry)}
				data-sveltekit-preload-data="off"
				onclick={() => onNavigate?.()}
				>{t('copy_docker_edit')}</a
			>
			<span class="text-muted-foreground">{t('copy_docker_next')}</span>
		</p>
	{/if}
</div>
{/if}
