<script lang="ts" module>
	import type { Project } from '$lib/api-types';

	/** What the switch needs of a project. */
	export type SwitchProject = Pick<Project, 'id' | 'name' | 'built_in'>;
</script>

<script lang="ts">
	import Power from '@lucide/svelte/icons/power';
	import PowerOff from '@lucide/svelte/icons/power-off';
	import { invalidateAll } from '$app/navigation';
	import { apiCall, failureMessage } from '$lib/api';
	import { BUILT_INS, builtInName, type BuiltInKey } from '$lib/built-in';
	import { CATALOG_CELL } from '$lib/catalog-copies';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { parseDatabase, parseItems, type Database } from '$lib/database-shape';
	import { t, textParts, type TextKey } from '$lib/i18n';
	import { rowMenuItems, type MenuItem } from '$lib/row-menu';
	import { toastBuiltInSwitch } from '$lib/success-toast';
	import { parseViewedRoute, type ViewedRoute } from '$lib/viewed-project';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import { RowMenu } from '@more-than-code/product-kit-web/row-menu';

	/**
	 * Turns one of Deploybot's built-in services off or on for this project only, for its owners and admins (api-v1
	 * v1.152, docs/spec-builtin-switch.md). In the entry's row it is an icon action as the other rows have; `asButton`
	 * is the Databases tab's button.
	 */
	let { builtIn, project, asButton = false }: { builtIn: BuiltInKey; project: SwitchProject; asButton?: boolean } = $props();

	const TEXT = {
		'web-server': { off: 'builtin_web_off', on: 'builtin_web_on' },
		'database-jobs': { off: 'builtin_db_off', on: 'builtin_db_on' },
		'file-copy': { off: 'builtin_copy_off', on: 'builtin_copy_on' }
	} as const satisfies Record<BuiltInKey, { off: TextKey; on: TextKey }>;

	const name = $derived(builtInName(builtIn));
	const key = $derived(BUILT_INS[builtIn].switch);
	const on = $derived(project.built_in?.[key].on !== false);
	const label = $derived(t(on ? 'builtin_turn_off_name' : 'builtin_turn_on_name', { name }));
	const Icon = $derived(on ? PowerOff : Power);
	const menuId = $props.id();

	let open = $state(false);
	/** What the open dialog does. It keeps this while the page changes under it. */
	let turnOn = $state(false);
	let sending = $state(false);
	let failure = $state<string | null>(null);
	/** What stops, read when the dialog opens. Null: not read, and the dialog says only what it knows. */
	let routes = $state.raw<ViewedRoute[] | null>(null);
	let databases = $state.raw<Database[] | null>(null);
	let asking = 0;

	function ask() {
		turnOn = !on;
		failure = null;
		routes = databases = null;
		open = true;
		if (turnOn || builtIn === 'file-copy') return;
		const mine = (asking += 1);
		const web = builtIn === 'web-server';
		apiCall(fetch, `/v1/projects/${project.id}/${web ? 'routes' : 'databases'}`).then(
			(value) => {
				if (mine !== asking) return;
				if (web) routes = parseItems(value, parseViewedRoute)?.items ?? null;
				else databases = parseItems(value, parseDatabase)?.items ?? null;
			},
			() => {}
		);
	}

	async function send() {
		if (sending) return;
		sending = true;
		failure = null;
		const wanted = turnOn;
		try {
			await apiCall(fetch, `/v1/projects/${project.id}/built-in`, { method: 'PUT', body: { [key]: wanted } });
			await invalidateAll();
			open = false;
			// Its notice is gone with the button in it.
			if (asButton) document.getElementById('databases-heading')?.focus();
			toastBuiltInSwitch(wanted, name);
		} catch (err) {
			failure = failureMessage(err);
		} finally {
			sending = false;
		}
	}

	let group = $state<HTMLDivElement | null>(null);

	/** Back to this row's button, which stays while its icon and words change. */
	function returnFocus(event: Event) {
		event.preventDefault();
		const shown = [...(group?.querySelectorAll('button') ?? [])].find((button) => button.offsetParent != null);
		shown?.focus();
	}

	const items = $derived(rowMenuItems([{ key: 'switch', label, phoneOnly: true }] satisfies MenuItem[], ask));
	const goodAt = (database: Database) => database.last_good && (database.last_good.finished_at ?? database.last_good.created_at);
</script>

{#snippet lastGood(list: Database[])}
	{@const only = list.length === 1 ? goodAt(list[0]) : null}
	{#if only}
		<p>{#each textParts('builtin_db_last') as part, index (index)}{#if part.name}<LocalTime iso={only} />{:else}{part.text}{/if}{/each}</p>
	{:else if !list.some(goodAt)}
		<p>{t('builtin_db_last_none')}</p>
	{:else}
		<p>{t('builtin_db_last_of')}</p>
		<ul class="list-disc pl-5">
			{#each list as database (database.name)}
				{@const at = goodAt(database)}
				<li class="wrap-anywhere"><span class="font-mono">{database.name}</span>: {#if at}<LocalTime iso={at} />{:else}{t('db_never')}{/if}</li>
			{/each}
		</ul>
	{/if}
{/snippet}

{#if asButton}
	<div bind:this={group} data-built-in-switch={key}>
		<Button type="button" size="sm" variant="outline" class="max-sm:min-h-11" aria-haspopup="dialog" aria-label={label} onclick={ask}>{t(on ? 'builtin_turn_off' : 'builtin_turn_on')}</Button>
	</div>
{:else}
	<!-- The same fixed slots as the other rows: [Turn off or on] [ ] [ ] [⋯], where the menu shows on a phone only. -->
	<div bind:this={group} class={CATALOG_CELL.actionsGroup} data-built-in-switch={key}>
		<span class="max-sm:hidden">
			<RowAction {label} icon={Icon}>
				{#snippet trigger(props)}
					<button {...props} type="button" aria-haspopup="dialog" aria-expanded={open} onclick={ask}><Icon class="size-4" /></button>
				{/snippet}
			</RowAction>
		</span>
		<span class="size-7 max-sm:hidden" aria-hidden="true"></span>
		<span class="size-7 max-sm:hidden" aria-hidden="true"></span>
		<RowMenu id={menuId} label={t('catalog_more_actions', { name })} subject={name} {items} keepSlot />
	</div>
{/if}

<Confirm
	bind:open
	title={t(turnOn ? 'builtin_on_title' : 'builtin_off_title', { name, project: project.name })}
	message={t(TEXT[builtIn][turnOn ? 'on' : 'off'])}
	confirmLabel={sending ? t('builtin_turning') : t(turnOn ? 'builtin_turn_on' : 'builtin_confirm_off')}
	cancelLabel={t('common_cancel')}
	destructive={!turnOn}
	busy={sending}
	onconfirm={send}
	onCloseAutoFocus={returnFocus}
>
	{#snippet details()}
		{#if !turnOn}
			<div class="grid gap-3 text-left text-sm" data-built-in-stops>
				{#if databases && databases.length > 0}<div class="grid gap-1">{@render lastGood(databases)}</div>{/if}
				{#if routes}
					{#if routes.length > 0}
						<div class="grid gap-1">
							<p>{t('builtin_web_off_list')}</p>
							<ul class="list-disc pl-5 font-mono">
								{#each routes as route (route.hostname + route.path_prefix)}<li class="wrap-anywhere">{route.hostname}{route.path_prefix}</li>{/each}
							</ul>
						</div>
					{:else}
						<p>{t('builtin_web_off_none')}</p>
					{/if}
				{/if}
				{#if builtIn === 'database-jobs'}<p>{t('builtin_db_kept')}</p>{/if}
				<p>{t('builtin_others')}</p>
			</div>
		{/if}
		{#if failure}
			<div role="alert"><Notice tone="error"><MessageText text={failure} /></Notice></div>
		{/if}
	{/snippet}
</Confirm>
