<script lang="ts">
	import type { BuiltInSwitch } from '$lib/api-types';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { t, textParts } from '$lib/i18n';

	/** Who turned a built-in service off for the project, and when: "Turned off by Ada on 31 Dec 2026, 14:20." */
	let { off }: { off: BuiltInSwitch } = $props();
</script>

{#if off.off_at}{#each textParts(off.off_by ? 'builtin_off_by' : 'builtin_off_since', { person: off.off_by }) as part, index (index)}{#if part.name}<LocalTime iso={off.off_at} />{:else}{part.text}{/if}{/each}{:else}{t('builtin_off_here')}{/if}
