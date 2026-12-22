<script lang="ts">
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import { enhance } from '$lib/forms';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import MessageText from '$lib/components/MessageText.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import type { AccessLevel, HostPrograms } from '$lib/api-types';
	import {
		accessLevelHelp,
		accessLevelText,
		grantableProjects,
		missingFromAllowlist,
		type AccessProject
	} from '$lib/host-access';
	import { t, textParts } from '$lib/i18n';
	import { tableUrl } from '$lib/table-url';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';

	type AccessRow = { project_id: string; project_name: string; level: AccessLevel; granted_at?: string | null };

	let {
		hostId,
		hostName,
		rows,
		projects,
		programs = null,
		setAction,
		removeAction,
		tableId = 'access',
		message = null,
		conflictProjectId = null
	}: {
		hostId: string;
		hostName: string;
		rows: AccessRow[];
		/** The org's projects: names for the grant form and slugs for the runner.toml note. */
		projects: AccessProject[];
		/** The host's reported policy: a deploy project missing from its allowlist gets a note. */
		programs?: Pick<HostPrograms, 'projects'> | null;
		setAction: string;
		removeAction: string;
		/** The table's URL state namespace (`<id>.sort`, `<id>.page`). */
		tableId?: string;
		/** This host's last access failure. */
		message?: string | null;
		/** A remove that came back 409: offer to move that project's services to the organization. */
		conflictProjectId?: string | null;
	} = $props();

	const showGranted = $derived(rows.some((row) => row.granted_at !== undefined));
	const columns = $derived<Column<AccessRow>[]>([
		{ key: 'project', label: t('common_project'), sortable: true, value: (row) => row.project_name },
		{ key: 'level', label: t('access_level'), sortable: true, value: (row) => row.level, class: 'whitespace-normal' },
		...(showGranted ? [{ key: 'granted', label: t('access_granted'), value: (row: AccessRow) => row.granted_at ?? null }] : []),
		{ key: 'actions', label: t('common_actions'), srLabel: true }
	]);
	/** With `items` the closed select shows the level's word, not its value. */
	const levels = $derived((['metrics', 'deploy'] as const).map((value) => ({ value, label: accessLevelText(value) })));
	const slugOf = $derived(new Map(projects.map((project) => [project.id, project.slug])));
	const choices = $derived(grantableProjects(projects, rows));
	const conflict = $derived(conflictProjectId ? (rows.find((row) => row.project_id === conflictProjectId) ?? null) : null);

	let grantProject = $state('');
	let grantLevel = $state<AccessLevel>('deploy');
	const grantSlug = $derived(choices.find((project) => project.id === grantProject)?.slug ?? null);
	const conflictNoticeId = $derived(`access-conflict-${hostId}`);
	// svelte-ignore state_referenced_locally
	const table = tableUrl(tableId);
</script>

<!-- The second gate (api-v1 v1.24, spec D-4): the host's root-owned runner.toml must list the project too. -->
{#snippet runnerNote(slug: string)}
	{#each textParts('access_runner_note') as part, index (index)}{#if part.name === 'slug'}<code>{slug}</code>{:else if part.name}<code>projects</code>{:else}{part.text}{/if}{/each}
{/snippet}

<div class="grid gap-3">
	<p class="text-muted-foreground text-sm">{t('access_help')}</p>
	{#if message && !conflict}
		<Notice tone="error"><MessageText text={message} /></Notice>
	{/if}
	{#if conflict}
		<div id={conflictNoticeId} tabindex="-1" class="grid gap-2 rounded-md focus-visible:ring-3 focus-visible:ring-ring">
			<Notice tone="error">
				{t('access_conflict', { project: conflict.project_name, host: hostName })}
			</Notice>
			<div>
				<ConfirmAction
					id="reassign-access-{hostId}-{conflict.project_id}"
					action={removeAction}
					label={t('access_move')}
					confirmLabel={t('access_move')}
					icon={UserMinus}
					destructive
					message={t('access_move_confirm', { project: conflict.project_name, host: hostName })}
					hidden={[
						{ name: 'host_id', value: hostId },
						{ name: 'project_id', value: conflict.project_id },
						{ name: 'reassign', value: '1' }
					]}
				/>
			</div>
		</div>
	{/if}
	{#if choices.length > 0}
		<form method="POST" action={setAction} class="grid gap-3 sm:max-w-md" use:enhance>
			<Input type="hidden" name="host_id" value={hostId} />
			<Label class="grid gap-1.5" for="grant-project-{hostId}">
				{t('common_project')}
				<Select.Root type="single" name="project_id" bind:value={grantProject}>
					<Select.Trigger id="grant-project-{hostId}" class="w-full">
						{choices.find((project) => project.id === grantProject)?.name ?? t('access_choose_project')}
					</Select.Trigger>
					<Select.Content>
						{#each choices as project (project.id)}
							<Select.Item value={project.id} label={project.name}>{project.name}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</Label>
			<Label class="grid gap-1.5" for="grant-level-{hostId}">
				{t('access_level')}
				<Select.Root type="single" name="level" items={levels} bind:value={grantLevel}>
					<Select.Trigger id="grant-level-{hostId}" class="w-full">
						<Select.Value />
					</Select.Trigger>
					<Select.Content>
						{#each levels as option (option.value)}
							<Select.Item value={option.value} label={option.label}>{option.label}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</Label>
			<p class="text-muted-foreground text-sm">{accessLevelHelp(grantLevel)}</p>
			{#if grantSlug && grantLevel === 'deploy'}
				<p class="text-sm">{@render runnerNote(grantSlug)}</p>
			{/if}
			<div>
				<Button type="submit" disabled={!choices.some((project) => project.id === grantProject)}>{t('access_grant')}</Button>
			</div>
		</form>
	{:else if projects.length > 0}
		<p class="text-muted-foreground text-sm">{t('access_all_granted')}</p>
	{/if}
	<h3 class="sr-only">{t('access_table', { host: hostName })}</h3>
	<DataTable
		{rows}
		{columns}
		label={t('access_table', { host: hostName })}
		empty={t('access_empty')}
		rowKey={(row) => row.project_id}
		pageSize={25}
		bind:sort={() => table.sort, (next) => (table.sort = next)}
		bind:page={() => table.page, (next) => (table.page = next)}
	>
		{#snippet cell(item, column)}
			{@const slug = slugOf.get(item.project_id) ?? null}
			{#if column.key === 'project'}
				{item.project_name}
			{:else if column.key === 'level'}
				<form method="POST" action={setAction} class="flex flex-wrap items-center gap-2 max-sm:inline-flex max-sm:align-middle" use:enhance>
					<Input type="hidden" name="host_id" value={hostId} />
					<Input type="hidden" name="project_id" value={item.project_id} />
					<Label class="sr-only" for="access-level-{hostId}-{item.project_id}">{t('access_level_for', { project: item.project_name })}</Label>
					<Select.Root type="single" name="level" items={levels} value={item.level}>
						<Select.Trigger id="access-level-{hostId}-{item.project_id}" class="w-28">
							<Select.Value />
						</Select.Trigger>
						<Select.Content>
							{#each levels as option (option.value)}
								<Select.Item value={option.value} label={option.label}>{option.label}</Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
					<RowAction type="submit" label={t('access_change_level', { project: item.project_name })} icon={KeyRound} />
				</form>
				{#if missingFromAllowlist(programs, item.level, slug)}
					<p class="text-muted-foreground mt-1 text-sm">{@render runnerNote(slug ?? '')}</p>
				{/if}
			{:else if column.key === 'granted'}
				<LocalTime iso={item.granted_at ?? null} />
			{:else}
				<ConfirmAction
					id="remove-access-{hostId}-{item.project_id}"
					action={removeAction}
					label={t('access_remove')}
					confirmLabel={t('access_remove')}
					icon={UserMinus}
					destructive
					message={t('access_remove_confirm', { project: item.project_name, host: hostName })}
					hidden={[
						{ name: 'host_id', value: hostId },
						{ name: 'project_id', value: item.project_id }
					]}
					rowLabel={t('access_remove_row', { project: item.project_name })}
					closeOnFailure
					failureFocusId={conflictNoticeId}
				/>
			{/if}
		{/snippet}
	</DataTable>
</div>
