<script lang="ts">
	import { t, textParts } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import { browser } from '$app/environment';
	import { apiCall } from '$lib/api';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import Power from '@lucide/svelte/icons/power';
	import { tick } from 'svelte';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { HostEdge } from '$lib/api-types';
	import { EDGE_POLICY_LINE, edgeRefreshMs, edgeStatusBadge } from '$lib/edge-routes';
	import { parseHostEdge } from '$lib/edge-shape';
	import { startHostsRefresh } from '$lib/hosts-refresh';
	import { actionUrlFrom } from '$lib/url';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';

	/**
	 * The host's edge (api-v1 v1.35 item 2): one Deploybot-managed Caddy on 80/443 that serves the routes of entries
	 * deployed here. Org owners and admins turn it on or off; the host's root must first allow it in runner.toml. A
	 * refusal (the runner.toml line, another process on 80 or 443) is the API's own text.
	 *
	 * The server applies or stops the edge after it has answered, so the open section re-reads the edge (DD 5tc7).
	 */
	let {
		hostId,
		hostName,
		edge: loaded,
		loadMessage = null,
		actionMessage = null,
		policyHref = null
	}: { hostId: string; hostName: string; edge: HostEdge | null; loadMessage?: string | null; actionMessage?: string | null; policyHref?: string | null } = $props();

	// A read counts only for the load it started from, so a fresh load or navigation always wins; a failed read keeps
	// what is shown. Only the edge is read, never the whole load, so changes staged in the policy form stay.
	let refreshed = $state.raw<{ base: HostEdge; edge: HostEdge } | null>(null);
	const edge = $derived(refreshed && refreshed.base === loaded ? refreshed.edge : loaded);
	const refreshMs = $derived(edge ? edgeRefreshMs(edge) : null);
	$effect(() => {
		if (!browser || refreshMs == null) return;
		const path = `/v1/hosts/${hostId}/edge`;
		return startHostsRefresh({
			doc: document,
			ms: refreshMs,
			refresh: async () => {
				const base = loaded;
				const next = parseHostEdge(await apiCall(fetch, path));
				if (base && next && base === loaded) refreshed = { base, edge: next };
			}
		});
	});

	const badge = $derived(edge ? edgeStatusBadge(edge.status) : null);
	const EDGE_ERROR_ID = 'edge-error';
	let turningOn = $state(false);
</script>

<section id="edge" class="mt-8 grid min-w-0 gap-3" aria-labelledby="edge-heading">
	<h2 id="edge-heading" class="text-lg font-semibold tracking-tight">{t('edge_title')}</h2>
	<p class="text-muted-foreground text-sm">
		{t('edge_about')}
	</p>
	{#if actionMessage}
		<!-- A refused Turn off closes its confirm and focuses this (failureFocusId). -->
		<div id={EDGE_ERROR_ID} tabindex="-1" class="max-w-full min-w-0 rounded-md break-words focus-visible:ring-3 focus-visible:ring-ring" data-edge-error>
			<Notice tone="error"><MessageText text={actionMessage} /></Notice>
		</div>
	{/if}
	{#if loadMessage}
		<Notice tone="error"><MessageText text={loadMessage} /></Notice>
	{:else if edge}
		<div class="flex min-w-0 flex-wrap items-center gap-2" role="status">
			<span class="text-sm font-medium">{edge.enabled ? t('common_on') : t('common_off')}</span>
			{#if badge}<StatusBadge status={badge.status} text={badge.text} />{/if}
			<span class="text-muted-foreground text-sm">{t('edge_routes', { count: edge.routes })}</span>
		</div>
		{#if edge.detail}
			<p class="text-sm break-words" data-edge-detail>{edge.detail}</p>
		{/if}
		<dl class="text-muted-foreground grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
			<dt>{t('edge_last_applied')}</dt>
			<dd><LocalTime iso={edge.applied_at} /></dd>
			{#if edge.config_hash}
				<dt>{t('edge_config')}</dt>
				<dd class="font-mono break-all">{edge.config_hash.slice(0, 16)}</dd>
			{/if}
		</dl>
		{#if !edge.available}
			<div class="grid min-w-0 gap-2" data-edge-unavailable>
				<p class="text-sm">
					{t('edge_unavailable')}
				</p>
				<CommandBlock command={EDGE_POLICY_LINE} label={t('runner_copy_line')} ariaLabel={t('runner_line')} />
				{#if policyHref}
					<p class="text-sm" data-edge-policy-link>
						{#each textParts('edge_policy_link') as part, index (index)}{#if part.name}<a class="underline underline-offset-4" href={policyHref}>{t('edge_policy_link_text')}</a>{:else}{part.text}{/if}{/each}
					</p>
				{/if}
			</div>
		{/if}
		<div class="flex flex-wrap gap-2">
			{#if edge.enabled}
				<ConfirmAction
					id="edge-off"
					action={actionUrlFrom(page.url, 'setEdge')}
					label={t('edge_turn_off')}
					confirmLabel={t('edge_turn_off')}
					icon={Power}
					destructive
					closeOnFailure
					failureFocusId={EDGE_ERROR_ID}
					hidden={[{ name: 'enabled', value: '0' }]}
					message={t('edge_off_confirm', { host: hostName })}
				/>
			{:else}
				<form
					method="POST"
					action={actionUrlFrom(page.url, 'setEdge')}
					use:enhance={({ cancel }) => {
						if (turningOn) {
							cancel();
							return;
						}
						turningOn = true;
						return async ({ update }) => {
							try {
								await update();
							} finally {
								turningOn = false;
							}
							await tick();
							document.getElementById(EDGE_ERROR_ID)?.focus();
						};
					}}
				>
					<Input type="hidden" name="enabled" value="1" />
					<Button type="submit" variant="outline" size="sm" disabled={!edge.available || turningOn} aria-busy={turningOn}>
						<Power class="size-4" />{turningOn ? t('edge_turning_on') : t('edge_turn_on')}
					</Button>
				</form>
			{/if}
		</div>
	{/if}
</section>
