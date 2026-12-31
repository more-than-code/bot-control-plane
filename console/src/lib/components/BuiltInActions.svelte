<script lang="ts">
	import Rocket from '@lucide/svelte/icons/rocket';
	import { invalidateAll } from '$app/navigation';
	import { apiCall } from '$lib/api';
	import type { HostEdge } from '$lib/api-types';
	import { builtInName, edgeLogsUrl, edgePolicyHref, setEdgeUrl, type BuiltInLine } from '$lib/built-in';
	import { CATALOG_CELL } from '$lib/catalog-copies';
	import CommandBlock from '$lib/components/CommandBlock.svelte';
	import LogsDrawer from '$lib/components/LogsDrawer.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { EDGE_POLICY_LINE } from '$lib/edge-routes';
	import { parseHostEdge } from '$lib/edge-shape';
	import { applyAction, postAction } from '$lib/forms';
	import { t, textParts } from '$lib/i18n';
	import { rowMenuItems, type MenuItem } from '$lib/row-menu';
	import { RUN_ICON } from '$lib/run-actions';
	import { toastBuiltIn } from '$lib/success-toast';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import { RowMenu } from '@more-than-code/product-kit-web/row-menu';

	/**
	 * Deploy or Stop of a built-in service on one host, and its log, for owners and admins of the organization
	 * (docs/spec-builtin-services.md). It is the host's own switch: Stop is offered on the host's page only, since it
	 * stops the service for every project there.
	 */
	let { line, canStop }: { line: BuiltInLine; canStop: boolean } = $props();

	const action = $derived(line.action === 'stop' && !canStop ? null : line.action);
	const name = $derived(builtInName(line.key));
	const onHost = $derived(t('copy_on_host', { name, host: line.host.name }));
	const labelOf = (kind: 'deploy' | 'stop') => (kind === 'deploy' ? t('menu_deploy', { name: onHost }) : t('run_name_stop', { name: onHost }));
	const menuId = $props.id();

	let open = $state(false);
	/** What the open dialog does. It keeps this while the row changes under it. */
	let asked = $state<'deploy' | 'stop'>('deploy');
	let sending = $state(false);
	let failure = $state<string | null>(null);
	/** Read when the dialog opens: whether the host allows it now, and how many addresses it serves. */
	let edge = $state.raw<HostEdge | null>(null);
	let asking = 0;
	const allowed = $derived(edge?.available ?? line.allowed);
	const denied = $derived(asked === 'deploy' && !allowed);
	const confirmLabel = $derived(asked === 'deploy' ? (sending ? t('builtin_deploying') : t('menu_deploy', { name })) : sending ? t('builtin_halting') : t('run_name_stop', { name }));
	const message = $derived.by(() => {
		const host = line.host.name;
		if (asked === 'stop') return edge ? t('builtin_web_stop_count', { host, count: edge.routes }) : t('builtin_web_stop', { host });
		return denied ? '' : t('builtin_web_deploy', { host });
	});

	function ask(kind: 'deploy' | 'stop') {
		asked = kind;
		failure = null;
		edge = null;
		open = true;
		// Without an answer the dialog says what the page already knows.
		const mine = (asking += 1);
		apiCall(fetch, `/v1/hosts/${line.host.id}/edge`).then(
			(value) => {
				if (mine === asking) edge = parseHostEdge(value);
			},
			() => {}
		);
	}

	async function send() {
		if (sending) return;
		sending = true;
		failure = null;
		const kind = asked;
		const host = line.host.name;
		try {
			const form = new FormData();
			form.set('enabled', kind === 'deploy' ? '1' : '0');
			const result = await postAction(setEdgeUrl(line.host.id), form);
			if (result.type === 'failure' || result.type === 'error') {
				const said = result.type === 'failure' ? result.data?.edgeMessage : null;
				failure = typeof said === 'string' ? said : t('api_failed');
				return;
			}
			// The switch answers with a way back to the host's page; anywhere else is the sign-in.
			if (result.type === 'redirect' && !result.location.startsWith('/hosts/')) return await applyAction(result);
			await invalidateAll();
			open = false;
			toastBuiltIn(kind, name, host);
		} finally {
			sending = false;
		}
	}

	let group = $state<HTMLDivElement | null>(null);

	/** Back to this row's button, or to its place when the row has no action now. */
	function returnFocus(event: Event) {
		event.preventDefault();
		const shown = [...(group?.querySelectorAll('button') ?? [])].find((button) => button.offsetParent != null);
		(shown ?? group)?.focus();
	}

	/** Below `sm` the menu opens the log. */
	let logsRequest = $state(0);
	const menu = $derived<MenuItem[]>([
		...(action ? [{ key: action, label: labelOf(action), phoneOnly: true, disabledReason: line.blockedReason }] : []),
		...(line.logs ? [{ key: 'logs' as const, label: t('run_name_logs', { name: onHost }), phoneOnly: true }] : [])
	]);
	const items = $derived(
		rowMenuItems(menu, (key) => {
			if (key === 'logs') logsRequest += 1;
			else ask(key === 'stop' ? 'stop' : 'deploy');
		})
	);
</script>

<!-- The same fixed slots as the other rows: [Deploy or Stop] [ ] [Logs] [⋯], where the menu shows on a phone only. -->
<div bind:this={group} tabindex="-1" class="{CATALOG_CELL.actionsGroup} outline-none" data-built-in-actions>
	{#if menu.length > 0}
		{#if action}<span class="max-sm:hidden">
			<RowAction label={labelOf(action)} icon={action === 'deploy' ? Rocket : RUN_ICON.stop} blockedReason={line.blockedReason}>
				{#snippet trigger(props)}
					{@const Icon = action === 'deploy' ? Rocket : RUN_ICON.stop}
					<button {...props} type="button" aria-haspopup="dialog" aria-expanded={open} onclick={() => ask(action)}>
						<Icon class="size-4" />
					</button>
				{/snippet}
			</RowAction>
		</span>{:else}<span class="size-7 max-sm:hidden" aria-hidden="true"></span>{/if}
		<span class="size-7 max-sm:hidden" aria-hidden="true"></span>
		<span class="max-sm:hidden">
			{#if line.logs}
				<LogsDrawer
					entryName={name}
					hostId={line.host.id}
					hostName={line.host.name}
					action={edgeLogsUrl(line.host.id)}
					about={t('builtin_web_log_about')}
					openRequest={logsRequest}
					fallbackFocusId={menuId}
				/>
			{:else}
				<span class="block size-7" aria-hidden="true"></span>
			{/if}
		</span>
		<RowMenu id={menuId} label={t('catalog_more_actions', { name: onHost })} subject={onHost} {items} keepSlot />
	{:else}
		<span class="size-7" aria-hidden="true"></span>
	{/if}
</div>

<Confirm
	bind:open
	title={labelOf(asked)}
	{message}
	{confirmLabel}
	cancelLabel={t('common_cancel')}
	destructive={asked === 'stop'}
	busy={sending}
	confirmDisabled={denied}
	onconfirm={send}
	onCloseAutoFocus={returnFocus}
>
	{#snippet details()}
		{#if denied}
			<div class="grid min-w-0 gap-2" data-built-in-denied>
				<p class="text-sm break-words">
					{#each textParts('builtin_web_denied', { host: line.host.name }) as part, index (index)}{#if part.name}<a class="underline underline-offset-4" href={edgePolicyHref(line.host.id)}>{t('builtin_web_denied_link')}</a>{:else}{part.text}{/if}{/each}
				</p>
				<CommandBlock command={EDGE_POLICY_LINE} label={t('runner_copy_line')} ariaLabel={t('runner_line')} />
			</div>
		{/if}
		{#if failure}
			<div role="alert"><Notice tone="error"><MessageText text={failure} /></Notice></div>
		{/if}
	{/snippet}
</Confirm>
