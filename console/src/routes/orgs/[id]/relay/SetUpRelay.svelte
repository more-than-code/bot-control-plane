<script lang="ts">
	import Plus from '@lucide/svelte/icons/plus';
	import { onMount } from 'svelte';
	import { FormDialog } from '@more-than-code/product-kit-web/form-dialog';
	import { Button } from '@more-than-code/product-kit-web/button';
	import type { Host } from '$lib/api-types';
	import { t } from '$lib/i18n';
	import { draftFor, dropDraft, guideStore, resumeAt, type GuideDraft, type LeftHost } from '$lib/relay-guide';
	import type { RelaySetup } from '$lib/relay-setup';
	import RelayGuide from './RelayGuide.svelte';

	/** The button that opens the guide: for a first relay, to go on with it, or for one more host. */
	let { orgId, setup, hosts, asked = false, onleft }: { orgId: string; setup: RelaySetup; hosts: readonly Host[]; /** The address asked for the guide. */ asked?: boolean; /** Called before a save that puts another relay in the place of the one with these hosts. */ onleft: (hosts: readonly LeftHost[]) => void } = $props();

	let open = $state(false);
	// Only this browser knows of a draft, so it is read once the page runs there.
	let draft = $state.raw<GuideDraft | null>(null);
	const read = () => (draft = draftFor(guideStore(), orgId, setup.relay));
	onMount(() => {
		read();
		open = asked;
	});

	const at = $derived(resumeAt(draft, setup.relay));
	const add = $derived(at == null && setup.relay != null);
	const label = $derived(t(at ? 'rguide_go_on' : add ? 'rguide_title_add' : 'rguide_title'));

	function over() {
		dropDraft(guideStore(), orgId);
		read();
	}
</script>

<div class="grid justify-items-start gap-2">
	<div class="flex flex-wrap items-center gap-2">
		<FormDialog bind:open onCloseComplete={read} {label} icon={add ? Plus : null} variant={add ? 'outline' : 'default'} title={t(draft?.add || add ? 'rguide_title_add' : 'rguide_title')} holdOutside>
			{#snippet children(settle, cancel)}
				<RelayGuide {orgId} {setup} {hosts} {add} from={at ?? (add ? 'host' : 'passkey')} {cancel} {onleft} done={() => settle('success')} />
			{/snippet}
		</FormDialog>
		{#if draft}<Button type="button" variant="outline" onclick={over}>{t('rguide_over')}</Button>{/if}
	</div>
	{#if draft && !draft.add}<p class="text-muted-foreground text-sm">{t('rguide_over_about')}</p>{/if}
</div>
