<script lang="ts">
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { upgradeLine, upgradeWentWrong } from '$lib/agent-upgrade';
	import type { AgentUpgrade } from '$lib/api-types';
	import { t, textParts } from '$lib/i18n';

	/** The host's agent upgrades, newest first, at least one. */
	let { upgrades }: { upgrades: AgentUpgrade[] } = $props();
</script>

<!-- Folded to one line (DD 6hl9), but open when the newest upgrade went wrong, so its reason is not hidden. -->
<details class="group mb-4 min-w-0" data-agent-upgrades open={upgradeWentWrong(upgrades[0].state)}>
	<summary class="text-muted-foreground hover:text-foreground flex min-h-11 w-fit cursor-pointer items-center gap-1 text-sm sm:min-h-6">
		<ChevronRight class="size-4 shrink-0 group-open:rotate-90" aria-hidden="true" />{t('hpage_upgrades')}
	</summary>
	<ul class="grid gap-0.5 ps-5 text-sm">
		{#each upgrades.slice(0, 5) as row (row.id)}
			<li>
				{#each textParts(row.started_by.name ? 'hpage_upgrade_row_by' : 'hpage_upgrade_row', { line: upgradeLine(row), name: row.started_by.name ?? '' }) as part, index (index)}{#if part.name}<LocalTime iso={row.started_at} />{:else}{part.text}{/if}{/each}
			</li>
		{/each}
	</ul>
</details>
