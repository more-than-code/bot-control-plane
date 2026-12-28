<script lang="ts">
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { EdgeRoute } from '$lib/api-types';
	import { routeStateBadge, routeUrl } from '$lib/edge-routes';
	import { t } from '$lib/i18n';

	/** An entry's public addresses with their state. */
	let { routes }: { routes: EdgeRoute[] } = $props();
</script>

<ul class="grid min-w-0 gap-0.5 text-sm">
	{#each routes as route (routeUrl(route))}
		{@const badge = routeStateBadge(route.state)}
		<li class="flex min-w-0 flex-wrap items-center gap-x-2 break-words" data-route={routeUrl(route)}>
			<span class="font-mono break-all">{routeUrl(route)}</span>
			<span class="text-muted-foreground">{t('route_to_port', { port: route.port })}</span>
			<StatusBadge status={badge.status} text={badge.text} />
			{#if route.client_ip_from === 'cloudflare'}<span class="text-muted-foreground">{t('route_behind')}</span>{/if}
			{#if route.no_store_paths.length > 0}<span class="text-muted-foreground">{t('route_no_store_list', { paths: route.no_store_paths.join(', ') })}</span>{/if}
		</li>
	{/each}
</ul>
