<script lang="ts">
	import { browser } from '$app/environment';
	import type { Snippet } from 'svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { t } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { ImageStatus, ProgramStatus } from '$lib/api-types';
	import { shortDigest } from '$lib/image-spec';
	import type { CatalogRunState } from '$lib/project-action';

	let {
		result,
		close
	}: {
		result: CatalogRunState;
		/** The only control: a Close button. There is no submit in a result. */
		close: Snippet;
	} = $props();

	let focusEl = $state<HTMLElement | null>(null);
	let closeWrap = $state<HTMLDivElement | null>(null);

	// Focus the outcome (notice or status line), else Close, once the result shows.
	$effect(() => {
		if (!browser) return;
		const target = focusEl ?? closeWrap?.querySelector('button') ?? null;
		target?.focus();
	});

	function statusLine(status: ProgramStatus | ImageStatus): string {
		if ('active_state' in status) {
			const pid = status.main_pid == null ? t('run_pid_none') : t('run_pid', { pid: status.main_pid });
			const ports = status.ports.length > 0 ? t('copy_ports', { ports: status.ports.join(', ') }) : t('run_ports_none');
			return `${status.unit} ${status.active_state} (${status.sub_state}) ${pid} ${ports}`;
		}
		const exit = status.exit_code == null ? t('run_exit_none') : t('copy_exit', { code: status.exit_code });
		const ports = status.ports.length > 0 ? t('copy_ports', { ports: status.ports.join(', ') }) : t('run_ports_none');
		const digest = shortDigest(status.digest);
		const name = status.container ?? t('deploy_unnamed');
		const restarts = t('run_restarts', { count: status.restart_count });
		return `${name} ${status.state} ${exit} ${restarts} ${digest ?? ports}`;
	}
</script>

<div class="grid gap-3">
	{#if result.message}
		<div bind:this={focusEl} tabindex="-1" class="max-w-full min-w-0 focus-visible:ring-3 focus-visible:ring-ring break-words">
			<Notice tone="error"><MessageText text={result.message} /></Notice>
		</div>
	{/if}
	{#if result.status && !('active_state' in result.status) && result.status.state === 'unknown'}
		<p role="status" tabindex="-1" class="flex flex-wrap items-center gap-2 break-all" bind:this={focusEl}>
			{result.status.container ?? t('deploy_unnamed')}
			<StatusBadge status="unknown" />
		</p>
	{:else if result.status}
		<p role="status" tabindex="-1" class="break-all" bind:this={focusEl}>{statusLine(result.status)}</p>
	{/if}
	<div class="flex flex-wrap items-center gap-2" bind:this={closeWrap}>
		{@render close()}
	</div>
</div>
