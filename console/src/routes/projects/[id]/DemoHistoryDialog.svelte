<script lang="ts">
	import History from '@lucide/svelte/icons/history';
	import { untrack } from 'svelte';
	import { apiCall, failureMessage } from '$lib/api';
	import type { EdgeRoute, Host, ImageDeploy, ImageEntry } from '$lib/api-types';
	import DrawerResize from '$lib/components/DrawerResize.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { DEMO_REFRESH_MS } from '$lib/demo';
	import { focusFallbackAfterClose } from '$lib/dialog-open';
	import { parseRouteList } from '$lib/edge-shape';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { t } from '$lib/i18n';
	import { isRecord, parseImageDeployDetail, parseImageDeployList } from '$lib/shape';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';
	import DeployHistory from './DeployHistory.svelte';
	import DeployLog from './DeployLog.svelte';
	import RouteList from './RouteList.svelte';

	/**
	 * The public demo only (docs/spec-public-demo.md, Part B): an entry's addresses, deploys and stored logs, with
	 * nothing to press that changes anything. Elsewhere they are in the Deploy and Edit drawers.
	 */
	let {
		entry,
		projectId,
		host,
		openRequest = 0,
		fallbackFocusId
	}: {
		entry: ImageEntry;
		projectId: string;
		/** The demo has one host. */
		host: Host | null;
		/** A new value (a counter) opens it: the row's "⋯" menu on a phone. */
		openRequest?: number;
		fallbackFocusId: string;
	} = $props();

	let open = $state(false);
	let deploys = $state.raw<ImageDeploy[] | null>(null);
	let routes = $state.raw<EdgeRoute[]>([]);
	let message = $state<string | null>(null);
	let log = $state.raw<{ deploy: ImageDeploy; lines: string[] | null } | null>(null);

	const project = $derived(`/v1/projects/${projectId}`);
	const history = $derived(`${project}/catalog/${entry.name}/deploys`);

	let requestSeen = untrack(() => openRequest);
	$effect(() => {
		if (openRequest === requestSeen) return;
		requestSeen = openRequest;
		open = true;
	});

	async function read() {
		if (!host) return;
		try {
			const [list, addresses] = await Promise.all([apiCall(fetch, `${history}?host_id=${host.id}`), apiCall(fetch, `${project}/routes`)]);
			const parsed = parseImageDeployList(list);
			const items = isRecord(addresses) && Array.isArray(addresses.items) ? addresses.items : [];
			if (!parsed) throw new Error('unexpected deploy list');
			deploys = parsed.items;
			routes = parseRouteList({ items: items.filter((item) => isRecord(item) && item.entry === entry.name) })?.items ?? [];
			message = null;
		} catch (err) {
			message = failureMessage(err);
		}
	}

	async function showLog(id: string) {
		if (!host) return;
		try {
			log = parseImageDeployDetail(await apiCall(fetch, `${history}/${id}?host_id=${host.id}`));
			message = log ? null : t('deploy_log_failed');
		} catch (err) {
			message = failureMessage(err);
		}
	}

	$effect(() => {
		if (!open) return;
		untrack(() => {
			log = null;
			void read();
		});
		const stop = startHostsRefresh({ doc: document, ms: DEMO_REFRESH_MS, refresh: read });
		return () => {
			stop();
			focusFallbackAfterClose(fallbackFocusId);
		};
	});
</script>

<Sheet.Root bind:open>
	<RowAction label={t('demo_history_of', { name: entry.name })} icon={History}>
		{#snippet trigger(props)}
			<Sheet.Trigger {...props}><History class="size-4" /></Sheet.Trigger>
		{/snippet}
	</RowAction>
	<Sheet.Content side="right" class="data-[side=right]:w-full data-[side=right]:sm:max-w-2xl">
		{#snippet after()}<DrawerResize type="deploy" />{/snippet}
		<Sheet.Header class="pr-12">
			<Sheet.Title class="break-all">{t('demo_history_of', { name: entry.name })}</Sheet.Title>
			<Sheet.Description>{t('demo_history_help')}</Sheet.Description>
		</Sheet.Header>
		<div class="grid min-h-0 content-start gap-4 overflow-y-auto px-4 pb-4">
			{#if message}<Notice tone="error"><MessageText text={message} /></Notice>{/if}
			{#if log}
				<div class="grid gap-2">
					<div><Button variant="outline" size="sm" onclick={() => (log = null)}>{t('deploy_back')}</Button></div>
					<DeployLog deploy={log.deploy} lines={log.lines} />
				</div>
			{:else}
				{#if routes.length > 0}
					<section class="grid gap-2">
						<h3 class="text-sm font-medium">{t('route_title')}</h3>
						<RouteList {routes} />
					</section>
				{/if}
				<section class="grid gap-2">
					<h3 class="text-sm font-medium">{t('deploy_history')}</h3>
					{#if deploys == null}
						{#if !message}<p class="text-muted-foreground text-sm">{t('deploy_loading_history')}</p>{/if}
					{:else if deploys.length === 0}
						<p class="text-muted-foreground text-sm">{t('deploy_none')}</p>
					{:else}
						<DeployHistory items={deploys} onShowLog={showLog} />
					{/if}
				</section>
			{/if}
		</div>
	</Sheet.Content>
</Sheet.Root>
