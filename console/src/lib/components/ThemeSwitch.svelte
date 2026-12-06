<script lang="ts">
	import Monitor from '@lucide/svelte/icons/monitor';
	import Moon from '@lucide/svelte/icons/moon';
	import Sun from '@lucide/svelte/icons/sun';
	import { untrack } from 'svelte';
	import type { Component } from 'svelte';
	import * as ToggleGroup from '@more-than-code/product-kit-web/toggle-group';
	import * as Tooltip from '@more-than-code/product-kit-web/tooltip';
	import { applyThemeClass, rememberTheme, type ThemeChoice } from '$lib/theme';

	let { value }: { value: ThemeChoice } = $props();

	let current = $state<ThemeChoice>(untrack(() => value));

	const choices: Array<{ value: ThemeChoice; label: string; icon: Component }> = [
		{ value: 'system', label: 'System', icon: Monitor },
		{ value: 'light', label: 'Light', icon: Sun },
		{ value: 'dark', label: 'Dark', icon: Moon }
	];

	function choose(nextTheme: string) {
		if (nextTheme !== 'system' && nextTheme !== 'light' && nextTheme !== 'dark') return;
		current = nextTheme;
		applyThemeClass(nextTheme);
		// The browser keeps the choice in a plain cookie (spec-console-embedded D6); no request.
		rememberTheme(nextTheme);
	}
</script>

<Tooltip.Provider>
	<div class="flex items-center">
		<ToggleGroup.Root
			type="single"
			value={current}
			onValueChange={choose}
			variant="outline"
			size="sm"
			aria-label="Theme"
		>
			{#each choices as choice (choice.value)}
				{@const Icon = choice.icon}
				<Tooltip.Root>
					<Tooltip.Trigger>
						{#snippet child({ props })}
							<ToggleGroup.Item
								{...props}
								value={choice.value}
								aria-label={choice.label}
								aria-current={choice.value === current ? 'true' : undefined}
							>
								<Icon class="size-4" />
								<span class="max-lg:hidden">{choice.label}</span>
							</ToggleGroup.Item>
						{/snippet}
					</Tooltip.Trigger>
					<Tooltip.Content>{choice.label}</Tooltip.Content>
				</Tooltip.Root>
			{/each}
		</ToggleGroup.Root>
	</div>
</Tooltip.Provider>
