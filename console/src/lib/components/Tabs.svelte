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
	import type { Component } from 'svelte';
	import { stripScrollBy } from '$lib/phone';

	let {
		items,
		current,
		label
	}: {
		/** `preload: 'off'` stops SvelteKit from running that tab's load on hover. */
		items: Array<{ key: string; label: string; href: string; preload?: 'off' }>;
		current: string;
		label: string;
	} = $props();

	/**
	 * Brings the current tab into view when the row scrolls (the phone layout), also after the tab changes. It
	 * moves only the row sideways, never the page.
	 */
	function showCurrent(nav: HTMLElement) {
		void current;
		const tab = nav.querySelector('[aria-current="page"]');
		if (tab) nav.scrollLeft += stripScrollBy(nav.getBoundingClientRect(), tab.getBoundingClientRect());
	}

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
</script>

<!-- Below sm the tabs are one row, edge to edge, that scrolls sideways (spec-console-phone §3.5); from sm they wrap. -->
<nav
	class="bg-muted mb-4 flex gap-1 overflow-x-auto p-1 max-sm:-mx-4 max-sm:px-4 sm:inline-flex sm:max-w-full sm:flex-wrap sm:rounded-lg"
	aria-label={label}
	{@attach showCurrent}
>
	{#each items as item (item.key)}
		{@const Icon = icons[item.key]}
		<a
			href={item.href}
			data-sveltekit-preload-data={item.preload}
			class="inline-flex shrink-0 items-center gap-1.5 rounded-md px-2.5 py-1 text-sm font-medium whitespace-nowrap max-sm:min-h-11 max-sm:px-3 {item.key === current
				? 'bg-background text-foreground shadow-sm'
				: 'text-muted-foreground hover:text-foreground'}"
			aria-current={item.key === current ? 'page' : undefined}>{item.label}{#if Icon}<Icon class="size-4" />{/if}</a>
	{/each}
</nav>
