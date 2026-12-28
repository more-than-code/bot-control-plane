<script lang="ts">
	import LocalTime from '$lib/components/LocalTime.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { ImageDeploy } from '$lib/api-types';
	import { deployLogNote } from '$lib/deploy-log';
	import { t, textLang } from '$lib/i18n';
	import { shortDigest } from '$lib/image-spec';

	/** One finished deploy with its stored reason and log tail (api-v1 v1.67). */
	let { deploy, lines }: { deploy: ImageDeploy; lines: string[] | null } = $props();
</script>

<p class="flex flex-wrap items-center gap-2 text-sm" role="status">
	<StatusBadge status={deploy.outcome} />
	{#if deploy.outcome !== 'auto_failed'}
		<span class="font-mono">{shortDigest(deploy.digest) ?? t('deploy_no_digest')}</span>
	{/if}
	<span class="text-muted-foreground"><LocalTime iso={deploy.finished_at ?? deploy.started_at} /></span>
	{#if deploy.via === 'agent'}
		<span class="text-muted-foreground">{t('deploy_by_agent')}</span>
	{/if}
	{#if deploy.reason}
		<span class="w-full break-words" lang={textLang(deploy.reason)}>{deploy.reason}</span>
	{/if}
</p>
{#if deployLogNote(lines)}
	<p class="text-muted-foreground text-sm">{deployLogNote(lines)}</p>
{:else}
	<!-- Like the deploy result's log: half the screen at most, scrolling inside. -->
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<pre
		role="region"
		tabindex="0"
		aria-label={t('deploy_stored_log')}
		class="bg-muted h-[min(50dvh,32rem)] min-h-40 shrink-0 overflow-auto rounded-lg p-2 font-mono text-xs whitespace-pre-wrap contain-size focus-visible:ring-3 focus-visible:ring-ring">{(lines ?? []).join('\n')}</pre>
{/if}
