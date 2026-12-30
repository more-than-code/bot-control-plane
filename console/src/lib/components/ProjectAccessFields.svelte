<script lang="ts">
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';
	import type { AccessLevel } from '$lib/api-types';
	import { accessLevelText } from '$lib/host-access';
	import { t } from '$lib/i18n';
	import { ACCESS_LEVELS, pickGrants, type Grant, type GrantProject } from '$lib/project-grants';

	/** The projects that may use a host being approved: a list that takes several, then one row with a level for each. */
	let { projects, grants = $bindable(), disabled = false, notes }: { projects: GrantProject[]; grants: Grant[]; disabled?: boolean; notes?: string } = $props();

	const nameOf = (id: string) => projects.find((project) => project.id === id)?.name ?? '';
	const closed = $derived(grants.length === 0 ? t('enroll_no_project') : grants.length === 1 ? nameOf(grants[0].project_id) : t('enroll_projects', { count: grants.length }));
	const levels = ACCESS_LEVELS.map((value) => ({ value, label: accessLevelText(value) }));

	function setLevel(id: string, value: string) {
		const level = ACCESS_LEVELS.find((known): known is AccessLevel => known === value);
		if (level) grants = grants.map((grant) => (grant.project_id === id ? { ...grant, level } : grant));
	}
</script>

<div class="grid min-w-0 gap-1.5">
	<Label for="enroll-project">{t('enroll_project_access')}</Label>
	<Select.Root type="multiple" {disabled} bind:value={() => grants.map((grant) => grant.project_id), (ids) => (grants = pickGrants(projects, ids, grants))}>
		<Select.Trigger id="enroll-project" class="w-full min-w-0" aria-describedby={notes}><span class="truncate">{closed}</span></Select.Trigger>
		<Select.Content class="max-w-[calc(100vw-2rem)]">
			{#each projects as project (project.id)}
				<Select.Item value={project.id} label={project.name}><span class="min-w-0 break-words whitespace-normal">{project.name}</span></Select.Item>
			{/each}
		</Select.Content>
	</Select.Root>
</div>
{#if grants.length > 0}
	<ul class="grid" aria-label={t('enroll_access_level')}>
		{#each grants as grant (grant.project_id)}
			<li class="flex min-h-11 min-w-0 items-center gap-3 border-b py-1 text-sm">
				<span class="min-w-0 flex-1 wrap-anywhere" translate="no">{nameOf(grant.project_id)}</span>
				<Select.Root type="single" {disabled} items={levels} bind:value={() => grant.level, (value) => setLevel(grant.project_id, value)}>
					<Select.Trigger class="w-28 shrink-0" aria-label={t('enroll_level_of', { project: nameOf(grant.project_id) })} aria-describedby={notes}>{accessLevelText(grant.level)}</Select.Trigger>
					<Select.Content>
						{#each levels as level (level.value)}
							<Select.Item value={level.value} label={level.label}>{level.label}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</li>
		{/each}
	</ul>
{/if}
