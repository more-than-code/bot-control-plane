<script lang="ts" module>
	import type { DemoAction } from '$lib/demo';

	/** A new `n` opens `action`: the row's "⋯" menu asks for it. */
	export type DemoRequest = { action: DemoAction; n: number };
</script>

<script lang="ts">
	import Rocket from '@lucide/svelte/icons/rocket';
	import { untrack } from 'svelte';
	import type { ImageEntry } from '$lib/api-types';
	import { demoInline, type DemoVersion } from '$lib/demo';
	import { demoSeat } from '$lib/demo-seat.svelte';
	import { focusFallbackAfterClose } from '$lib/dialog-open';
	import { t, type TextKey } from '$lib/i18n';
	import { cn } from '$lib/utils';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';

	/**
	 * The public demo only (docs/spec-public-demo.md, Part C): deploys one of the three versions, and asks before the
	 * other four actions. The real console's Deploy drawer deploys the image an entry names, which a visitor can't change.
	 */
	let { entry, request = null, fallbackFocusId }: { entry: ImageEntry; request?: DemoRequest | null; fallbackFocusId: string } = $props();

	const VERSIONS: Array<{ version: DemoVersion; label: TextKey; note?: TextKey }> = [
		{ version: 'v1', label: 'demo_v1' },
		{ version: 'v2', label: 'demo_v2' },
		{ version: 'broken', label: 'demo_broken', note: 'demo_broken_note' }
	];

	let deploying = $state(false);
	let version = $state<DemoVersion>('v1');
	let asking = $state(false);
	let asked = $state<Exclude<DemoAction, 'deploy'>>('restart');

	const ask = $derived(
		{
			restart: { title: t('run_restart'), message: t('demo_ask_restart', { name: entry.name }) },
			rollback: { title: t('demo_rollback'), message: t('demo_ask_rollback', { name: entry.name, version: demoInline(demoSeat.view?.previous ?? null) }) },
			stop: { title: t('run_stop'), message: t('demo_ask_stop', { name: entry.name }) },
			remove: { title: t('demo_remove'), message: t('demo_ask_remove', { name: entry.name }) }
		}[asked]
	);

	let seen = untrack(() => request?.n ?? 0);
	$effect(() => {
		if (!request || request.n === seen) return;
		seen = request.n;
		if (request.action === 'deploy') deploying = true;
		else {
			asked = request.action;
			asking = true;
		}
	});

	// Opens on the version to try next.
	$effect(() => {
		if (!deploying) return;
		untrack(() => (version = demoSeat.view?.version === 'v1' ? 'v2' : 'v1'));
		return () => focusFallbackAfterClose(fallbackFocusId);
	});

	function deploy() {
		deploying = false;
		void demoSeat.act('deploy', version);
	}
</script>

<Sheet.Root bind:open={deploying}>
	<RowAction label={t('deploy_title', { name: entry.name })} icon={Rocket} disabled={demoSeat.busy}>
		{#snippet trigger(props)}
			<Sheet.Trigger {...props}><Rocket class="size-4" /></Sheet.Trigger>
		{/snippet}
	</RowAction>
	<Sheet.Content side="right" class="data-[side=right]:w-full data-[side=right]:sm:max-w-md">
		<Sheet.Header class="pr-12">
			<Sheet.Title class="break-all">{t('deploy_title', { name: entry.name })}</Sheet.Title>
			<Sheet.Description>{t('demo_choose')}</Sheet.Description>
		</Sheet.Header>
		<div role="radiogroup" aria-label={t('demo_choose')} class="grid min-h-0 flex-1 content-start gap-2 overflow-y-auto px-4">
			{#each VERSIONS as item (item.version)}
				<Button
					variant={version === item.version ? 'default' : 'outline'}
					role="radio"
					aria-checked={version === item.version}
					class="h-auto min-h-11 flex-col items-start gap-0.5 py-2 text-left whitespace-normal"
					onclick={() => (version = item.version)}
				>
					<span>{t(item.label)}</span>
					{#if item.note}<span class={cn('text-xs font-normal', version !== item.version && 'text-muted-foreground')}>{t(item.note)}</span>{/if}
				</Button>
			{/each}
		</div>
		<Sheet.Footer class="bg-popover border-t">
			<div class="flex flex-wrap items-center gap-2">
				<Button disabled={demoSeat.busy} onclick={deploy}>{t('deploy_action')}</Button>
				<Sheet.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('common_cancel')}</Sheet.Close>
			</div>
		</Sheet.Footer>
	</Sheet.Content>
</Sheet.Root>
<Confirm
	bind:open={asking}
	title={ask.title}
	message={ask.message}
	confirmLabel={ask.title}
	cancelLabel={t('common_cancel')}
	destructive={asked === 'remove'}
	confirmDisabled={demoSeat.busy}
	onconfirm={() => {
		asking = false;
		void demoSeat.act(asked);
	}}
	onCloseAutoFocus={(event) => {
		event.preventDefault();
		document.getElementById(fallbackFocusId)?.focus();
	}}
/>
