<script lang="ts">
	import { enhance } from '$lib/forms';
	import { beforeNavigate, invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import Save from '@lucide/svelte/icons/save';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import Undo2 from '@lucide/svelte/icons/undo-2';
	import { DataTable, searchRows, type Column } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { untrack } from 'svelte';
	import { keysAfter, secretSaveBody, unsavedLeave, type HostFileKey, type StagedChange } from '$lib/host-files';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import SecretKeyDialog from './SecretKeyDialog.svelte';

	/**
	 * A secret host file (spec §2.8): key names with set or unset, never a value. Set value, Remove and Add key
	 * stage changes in this component's memory; Save sends them in one PUT, Discard drops them. A failed Save
	 * keeps them and reads the file again (a 409 means someone else saved first).
	 */
	let {
		orgId,
		name,
		keys,
		latest,
		message = null,
		onStaged
	}: {
		orgId: string;
		name: string;
		keys: HostFileKey[];
		latest: number | null;
		/** The last Save's failure message. */
		message?: string | null;
		/** Whether changes are staged and not saved. */
		onStaged?: (staged: boolean) => void;
	} = $props();

	/** The file this editor was opened for; the page remounts the editor for another file. */
	const owner = untrack(() => name);
	let staged = $state<Record<string, StagedChange>>({});
	/** A navigation away was stopped once because of staged changes. */
	let warned = $state(false);
	let saving = $state(false);
	let conflict = $state(false);
	const count = $derived(Object.keys(staged).length);

	$effect(() => {
		onStaged?.(count > 0);
		if (count === 0) warned = false;
	});

	// Leaving with staged changes: a page unload gets the browser's prompt; a link is stopped once with a note.
	beforeNavigate((navigation) => {
		const decision = unsavedLeave({
			unsaved: count > 0,
			saving,
			type: navigation.type,
			to: navigation.to?.url ?? null,
			here: page.url,
			name: owner,
			warned
		});
		if (decision === 'go') return;
		navigation.cancel();
		if (decision === 'warn') warned = true;
	});

	function stage(key: string, value: string) {
		staged = { ...staged, [key]: { op: 'set', value } };
	}

	function stageRemove(key: string) {
		staged = { ...staged, [key]: { op: 'remove' } };
	}

	function unstage(key: string) {
		const next = { ...staged };
		delete next[key];
		staged = next;
	}

	function discard() {
		staged = {};
		conflict = false;
	}

	/** Existing keys, then keys staged to be added. */
	const rows = $derived<HostFileKey[]>([
		...keys,
		...Object.keys(staged)
			.filter((key) => !keys.some((item) => item.name === key))
			.sort()
			.map((key) => ({ name: key, set: false }))
	]);

	const columns: Column<HostFileKey>[] = [
		{ key: 'name', label: 'Key', sortable: true, searchable: true, value: (row) => row.name },
		{ key: 'set', label: 'Value', sortable: true, searchable: false, value: (row) => (row.set ? 'set' : 'unset') },
		{ key: 'staged', label: 'Change', searchable: false, value: (row) => staged[row.name]?.op ?? '' },
		{ key: 'actions', label: 'Actions', srLabel: true, class: 'text-right' }
	];
	const table = tableUrl('filekeys');
	const shown = $derived(searchRows(rows, columns, table.values.q));
</script>

<p class="text-muted-foreground text-sm">
	Values are stored encrypted and never shown. Set value, Remove and Add key are staged here; Save makes one new version, and
	Apply puts the latest version on the host.
</p>
<FilterBar
	bind:query={() => table.values.q, (next) => (table.values.q = next)}
	searchLabel="Search keys"
	count={shown.length}
	total={rows.length}
	active={table.values.q !== ''}
	onclear={() => table.reset(['q'])}
/>
<DataTable
	rows={shown}
	{columns}
	label="Keys of {name}"
	empty="No keys yet. Add one."
	emptyFiltered="No matching keys."
	total={rows.length}
	rowKey={(row) => row.name}
	defaultSort={{ key: 'name', dir: 'asc' }}
	pageSize={25}
	resetOn={[table.values.q]}
	bind:sort={() => table.sort, (next) => (table.sort = next)}
	bind:page={() => table.page, (next) => (table.page = next)}
>
	{#snippet cell(row, column)}
		{@const change = staged[row.name]}
		{#if column.key === 'name'}
			<span class="font-mono">{row.name}</span>
		{:else if column.key === 'set'}
			{#if keys.some((item) => item.name === row.name)}
				<StatusBadge status={row.set ? 'up' : 'unknown'} text={row.set ? 'set' : 'unset'} />
			{:else}
				<span class="text-muted-foreground">new</span>
			{/if}
		{:else if column.key === 'staged'}
			{#if change}<Badge variant="outline" data-staged={change.op}>{change.op === 'set' ? 'will be set' : 'will be removed'}</Badge>{/if}
		{:else}
			<span class="inline-flex items-center gap-1">
				{#if change}
					<RowAction label="Undo {row.name}" icon={Undo2} onclick={() => unstage(row.name)} />
				{:else}
					<SecretKeyDialog key={row.name} onStage={stage} />
					<RowAction
						label="Remove {row.name}"
						icon={Trash2}
						destructive
						blockedReason={keysAfter(keys, { ...staged, [row.name]: { op: 'remove' } }) === 0 ? 'A secret file keeps at least one key.' : null}
						onclick={() => stageRemove(row.name)}
					/>
				{/if}
			</span>
		{/if}
	{/snippet}
</DataTable>

<div class="flex flex-wrap items-center gap-2">
	<SecretKeyDialog onStage={stage} />
</div>

{#if count > 0}
	<section class="grid gap-2" aria-labelledby="host-file-staged-heading">
		<h4 id="host-file-staged-heading" class="text-sm font-medium">Staged changes</h4>
		<ul class="text-sm" data-staged-list>
			{#each Object.entries(staged).sort(([a], [b]) => (a < b ? -1 : 1)) as [key, change] (key)}
				<li><span class="font-mono">{key}</span> {change.op === 'set' ? 'will be set' : 'will be removed'}</li>
			{/each}
		</ul>
		{#if warned}
			<Notice tone="info">You have staged changes. Save them, or follow the link again to leave without saving.</Notice>
		{/if}
		{#if conflict}
			<Notice tone="info">The file changed since you opened it (now {latest == null ? 'no version' : `v${latest}`}). Your staged changes are kept; Save puts them on top of it.</Notice>
		{/if}
		{#if message}
			<Notice tone="error">{message}</Notice>
		{/if}
		<form
			method="POST"
			action={actionUrlFrom(page.url, 'saveSecretFile')}
			class="flex flex-wrap items-center gap-2"
			use:enhance={({ formData, cancel }) => {
				const body = saving ? null : secretSaveBody(owner, name, keys, staged);
				if (!body) {
					cancel();
					return;
				}
				// The values join the post here and exist nowhere else in the page's markup.
				formData.set('changes', JSON.stringify(body));
				saving = true;
				return async ({ result, update }) => {
					try {
						await update({ reset: false });
						if (result.type === 'success') discard();
						else if (result.type === 'failure') {
							conflict = result.status === 409;
							await invalidateAll();
						}
					} finally {
						saving = false;
					}
				};
			}}
		>
			<Input type="hidden" name="org" value={orgId} />
			<Input type="hidden" name="name" value={name} />
			<Input type="hidden" name="base_version" value={String(latest ?? 0)} />
			<Button type="submit" aria-disabled={saving ? 'true' : undefined} class={saving ? 'opacity-50' : undefined}
				><Save class="size-4" />Save {count} {count === 1 ? 'change' : 'changes'}</Button
			>
			<Button type="button" variant="outline" onclick={discard}>Discard</Button>
		</form>
	</section>
{/if}
