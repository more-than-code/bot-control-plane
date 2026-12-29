<script lang="ts">
	import History from '@lucide/svelte/icons/history';
	import { failureMessage } from '$lib/api';
	import DrawerResize from '$lib/components/DrawerResize.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { t } from '$lib/i18n';
	import { shortDigest } from '$lib/image-spec';
	import { viewedHistory, type ViewedDeploy, type ViewedHost } from '$lib/viewed-project';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';

	/** An app's deployments on every host of the project: version, result and time (api-v1 v1.126, the short answers). */
	let { projectId, name, hosts }: { projectId: string; name: string; hosts: ViewedHost[] } = $props();

	let open = $state(false);
	let deploys = $state.raw<ViewedDeploy[] | null>(null);
	let message = $state<string | null>(null);
	const hostName = (id: string) => hosts.find((host) => host.id === id)?.name ?? '';

	$effect(() => {
		if (!open) return;
		let live = true;
		deploys = null;
		message = null;
		viewedHistory(fetch, projectId, name, hosts.map((host) => host.id)).then(
			(read) => {
				if (live) deploys = read;
			},
			(err) => {
				if (live) message = failureMessage(err);
			}
		);
		return () => (live = false);
	});
</script>

<Sheet.Root bind:open>
	<RowAction label={t('view_history_of', { name })} icon={History}>
		{#snippet trigger(props)}
			<Sheet.Trigger {...props}><History class="size-4" /></Sheet.Trigger>
		{/snippet}
	</RowAction>
	<Sheet.Content side="right" class="data-[side=right]:w-full data-[side=right]:sm:max-w-2xl">
		{#snippet after()}<DrawerResize type="deploy" />{/snippet}
		<Sheet.Header class="pr-12">
			<Sheet.Title class="break-all">{t('view_history_of', { name })}</Sheet.Title>
			<Sheet.Description>{t('view_history_help')}</Sheet.Description>
		</Sheet.Header>
		<div class="min-h-0 overflow-y-auto px-4 pb-4 text-sm" aria-live="polite">
			{#if message}
				<Notice tone="error"><MessageText text={message} /></Notice>
			{:else if deploys == null}
				<p class="text-muted-foreground">{t('deploy_loading_history')}</p>
			{:else if deploys.length === 0}
				<p class="text-muted-foreground">{t('deploy_none')}</p>
			{:else}
				<ul class="grid gap-2">
					{#each deploys as deploy (deploy.id)}
						<li class="flex flex-wrap items-center gap-2">
							<StatusBadge status={deploy.outcome} />
							<span class="font-mono">{shortDigest(deploy.digest) ?? t('deploy_no_digest')}</span>
							<span class="break-all">{hostName(deploy.host_id)}</span>
							<span class="text-muted-foreground"><LocalTime iso={deploy.finished_at ?? deploy.started_at} /></span>
						</li>
					{/each}
				</ul>
			{/if}
		</div>
	</Sheet.Content>
</Sheet.Root>
