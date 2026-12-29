<script lang="ts">
	import Boxes from '@lucide/svelte/icons/boxes';
	import ClipboardCheck from '@lucide/svelte/icons/clipboard-check';
	import Cpu from '@lucide/svelte/icons/cpu';
	import Database from '@lucide/svelte/icons/database';
	import FileCog from '@lucide/svelte/icons/file-cog';
	import FolderKanban from '@lucide/svelte/icons/folder-kanban';
	import LayoutDashboard from '@lucide/svelte/icons/layout-dashboard';
	import Library from '@lucide/svelte/icons/library';
	import Server from '@lucide/svelte/icons/server';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import SquareTerminal from '@lucide/svelte/icons/square-terminal';
	import Users from '@lucide/svelte/icons/users';
	import { AppNav } from '@more-than-code/product-kit-web/app-shell';
	import type { Component } from 'svelte';

	let {
		items,
		current,
		label
	}: {
		/** `short` is the phone bar's label when `label` is too long for it. `preload: 'off'` stops SvelteKit from running that tab's load on hover. */
		items: Array<{ key: string; label: string; short?: string; href: string; preload?: 'off' }>;
		current: string;
		label: string;
	} = $props();

	/** By the tab's key. */
	const icons: Record<string, Component> = {
		projects: FolderKanban,
		hosts: Server,
		catalog: Library,
		databases: Database,
		overview: LayoutDashboard,
		processes: Cpu,
		services: Boxes,
		check: ClipboardCheck,
		files: FileCog,
		policy: ShieldCheck,
		ssh: SquareTerminal,
		members: Users,
		settings: SettingsIcon
	};

	const places = $derived(items.map((item) => ({ href: item.href, label: item.label, short: item.short, icon: icons[item.key] })));
	const currentHref = $derived(items.find((item) => item.key === current)?.href ?? '');
</script>

<!-- Below sm the tabs are the kit's bottom tab bar, with More past five (spec-console-phone §3.5); from sm a row that wraps. -->
<nav class="bg-muted mb-4 inline-flex max-w-full flex-wrap gap-1 rounded-lg p-1 max-sm:hidden" aria-label={label}>
	{#each items as item (item.key)}
		{@const Icon = icons[item.key]}
		<a
			href={item.href}
			data-sveltekit-preload-data={item.preload}
			class="inline-flex shrink-0 items-center gap-1.5 rounded-md px-2.5 py-1 text-sm font-medium whitespace-nowrap {item.key === current
				? 'bg-background text-foreground shadow-sm'
				: 'text-muted-foreground hover:text-foreground'}"
			aria-current={item.key === current ? 'page' : undefined}>{item.label}{#if Icon}<Icon class="size-4" />{/if}</a>
	{/each}
</nav>
{#if places.length > 1}
	<!-- AppNav also holds a row of tabs for wide screens; the page keeps its own above. A press loads a tab, a pointer passing over the bar does not. -->
	<div class="contents sm:hidden" data-sveltekit-preload-data="tap">
		<AppNav items={places} pathname={currentHref} isCurrent={(here, href) => here === href} {label} />
	</div>
{/if}
