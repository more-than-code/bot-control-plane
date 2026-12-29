<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { EnvSet, EnvSetKey, Project } from '$lib/api-types';
	import { t } from '$lib/i18n';
	import { usedByText } from '$lib/settings-auto';

	/** Settings for a visitor of the public demo: what an admin sees, without any way to change it. */
	let { project, envSets, message = null }: { project: Project; envSets: EnvSet[]; message?: string | null } = $props();

	const columns = $derived<Column<EnvSetKey>[]>([
		{ key: 'key', label: t('editor_key') },
		{ key: 'value', label: t('value_label'), class: 'whitespace-normal' },
		{ key: 'kind', label: t('value_kind') }
	]);
</script>

<p class="text-muted-foreground mb-4 text-sm">{t('demo_settings_note')}</p>
<Card.Root id="protection" class="mb-4">
	<Card.Header>
		<Card.Title>{t('prot_title')}</Card.Title>
		<Card.Description>{t('prot_about')}</Card.Description>
	</Card.Header>
	<Card.Content>
		<Badge variant="outline">{project.protected === true ? t('common_on') : t('common_off')}</Badge>
	</Card.Content>
</Card.Root>
<Card.Root id="env-sets">
	<Card.Header>
		<Card.Title>{t('env_sets')}</Card.Title>
		<Card.Description>{t('demo_env_about')}</Card.Description>
	</Card.Header>
	<Card.Content class="grid gap-4">
		{#if message}
			<Notice tone="error">{message}</Notice>
		{:else if envSets.length === 0}
			<p class="text-muted-foreground text-sm">{t('psettings_env_none')}</p>
		{/if}
		{#each envSets as set (set.name)}
			<section class="grid min-w-0 gap-2" aria-labelledby={`env-set-${set.name}`}>
				<h3 id={`env-set-${set.name}`} class="font-mono text-sm font-medium">{set.name}</h3>
				<DataTable rows={set.keys} {columns} label={t('envset_table', { set: set.name })} empty={t('envset_empty')} rowKey={(item) => item.key}>
					{#snippet cell(item, column)}
						{#if column.key === 'key'}
							<span class="font-mono wrap-anywhere">{item.key}</span>
						{:else if column.key === 'value'}
							{#if item.is_secret}
								<span class="text-muted-foreground text-sm">{t('demo_secret_value')}</span>
							{:else}
								<span class="font-mono text-sm wrap-anywhere">{item.value ?? ''}</span>
							{/if}
						{:else}
							<Badge variant="outline">{item.is_secret ? t('envset_secret') : t('envset_plain')}</Badge>
						{/if}
					{/snippet}
				</DataTable>
				{#if set.used_by}<p class="text-muted-foreground text-xs break-words">{usedByText(set.used_by)}</p>{/if}
			</section>
		{/each}
	</Card.Content>
</Card.Root>
