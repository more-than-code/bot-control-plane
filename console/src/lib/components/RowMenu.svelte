<script lang="ts">
	import Ellipsis from '@lucide/svelte/icons/ellipsis';
	import { Button, buttonVariants } from '$lib/components/ui/button';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import { phone, SHEET_ROW } from '$lib/phone';
	import { menuOnWide, sheetItemLabel, type MenuItem, type MenuKey } from '$lib/row-menu';
	import { cn } from '$lib/utils';
	import PhoneSheet from './PhoneSheet.svelte';

	let {
		id,
		label,
		items,
		onSelect,
		disabled = false,
		subject,
		drop = []
	}: {
		/** The ⋯ button's id: dialogs opened from the menu return focus here. */
		id: string;
		/** Accessible name and tooltip of the ⋯ button, e.g. "More actions for web". */
		label: string;
		items: MenuItem[];
		onSelect: (key: MenuKey) => void;
		disabled?: boolean;
		/** The row's name: the title of the phone sheet. Default: `label`. */
		subject?: string;
		/** Names the phone sheet drops from the end of each item, because its title says them. Default: `subject`. */
		drop?: string[];
	} = $props();

	const wide = $derived(menuOnWide(items));

	/** After the menu has closed and returned focus to its button, so the dialog it opens keeps focus. */
	function select(key: MenuKey) {
		setTimeout(() => onSelect(key), 0);
	}

	// The phone sheet (spec-console-phone §3.1): the chosen action runs once the sheet has finished closing.
	let sheetOpen = $state(false);
	let chosen: MenuKey | null = null;
	const dropped = $derived(drop.length > 0 ? drop : subject ? [subject] : []);

	function choose(key: MenuKey) {
		chosen = key;
		sheetOpen = false;
	}

	function sheetClosed() {
		const key = chosen;
		chosen = null;
		if (key) onSelect(key);
	}

	$effect(() => {
		if (!phone.current) sheetOpen = false;
	});
</script>

<!-- One slot of the row's icon grid. From `sm` up it is empty when every item has its own icon there. -->
{#if items.length === 0}
	<span class="size-7" aria-hidden="true" data-empty-slot></span>
{:else}
	{#if !wide}
		<span class="size-7 max-sm:hidden" aria-hidden="true" data-empty-slot></span>
	{/if}
	{#if phone.current}
		<PhoneSheet
			bind:open={sheetOpen}
			title={subject ?? label}
			triggerId={id}
			triggerClass={cn(buttonVariants({ variant: 'ghost', size: 'icon-sm' }), 'max-sm:size-11', !wide && 'sm:hidden')}
			triggerLabel={label}
			triggerProps={{ disabled, 'data-row-menu': items.map((item) => item.key).join(' ') }}
			onCloseComplete={sheetClosed}
		>
			{#snippet trigger()}
				<Ellipsis class="size-4" />
			{/snippet}
			{#each items as item (item.key)}
				<button
					type="button"
					class={cn(SHEET_ROW, item.destructive && 'text-destructive', item.disabledReason != null && 'text-muted-foreground')}
					aria-label={item.label}
					aria-disabled={item.disabledReason != null ? 'true' : undefined}
					data-menu-key={item.key}
					onclick={() => {
						if (item.disabledReason == null) choose(item.key);
					}}
				>
					<span class="flex min-w-0 flex-col">
						<span class="break-words">{sheetItemLabel(item.label, dropped)}</span>
						{#if item.disabledReason}<span class="text-sm">{item.disabledReason}</span>{/if}
					</span>
				</button>
			{/each}
		</PhoneSheet>
	{:else}
	<DropdownMenu.Root>
		<DropdownMenu.Trigger>
			{#snippet child({ props })}
				<Button
					{...props}
					{id}
					variant="ghost"
					size="icon-sm"
					class={cn('max-sm:size-11', !wide && 'sm:hidden')}
					aria-label={label}
					title={label}
					{disabled}
					data-row-menu={items.map((item) => item.key).join(' ')}
				>
					<Ellipsis class="size-4" />
				</Button>
			{/snippet}
		</DropdownMenu.Trigger>
		<DropdownMenu.Content align="end" class="w-auto min-w-48">
			{#each items as item (item.key)}
				<DropdownMenu.Item
					class={cn(item.phoneOnly && 'sm:hidden', 'max-sm:min-h-11')}
					variant={item.destructive ? 'destructive' : 'default'}
					disabled={item.disabledReason != null}
					title={item.disabledReason ?? undefined}
					onSelect={() => select(item.key)}
					data-menu-key={item.key}
				>
					{item.label}{#if item.disabledReason}<span class="sr-only">. {item.disabledReason}</span>{/if}
				</DropdownMenu.Item>
			{/each}
		</DropdownMenu.Content>
	</DropdownMenu.Root>
	{/if}
{/if}
