<script lang="ts">
	import Bell from '@lucide/svelte/icons/bell';
	import BellOff from '@lucide/svelte/icons/bell-off';
	import * as DropdownMenu from '@more-than-code/product-kit-web/dropdown-menu';
	import { Switch } from '@more-than-code/product-kit-web/switch';
	import { SHEET_ROW, SHEET_RULE } from '@more-than-code/product-kit-web';
	import {
		browserNotifications,
		browserPrefs,
		readPref,
		switchView,
		toggleDesktop,
		type SwitchView
	} from '$lib/desktop-notify';
	import { t } from '$lib/i18n';
	import { cn } from '$lib/utils';

	/**
	 * The account menu's "Desktop notifications" row (spec-console-live-updates §0 item 2, §2.6), passed to the kit's
	 * `AccountMenu` as its `extra`: a checkbox item in the dropdown (`where="menu"`), a switch row in the phone's sheet
	 * (`where="sheet"`). Off by default; turning it on asks the browser's permission from this click only. Its state is
	 * read at once (the menu and the sheet mount their content only when open, so there is no pop-in) and bound through
	 * `toggleDesktop`, so a dismissed prompt or a failed save shows off. Hidden without browser support; "Blocked in this
	 * browser's settings" once the browser denied. The rules are `$lib/desktop-notify.ts`.
	 */
	let { where }: { where: 'menu' | 'sheet' } = $props();

	let view = $state<SwitchView>(switchView(browserNotifications(), readPref(browserPrefs())));

	async function changed(next: boolean): Promise<void> {
		view = await toggleDesktop(browserNotifications(), browserPrefs(), next);
	}
</script>

{#if view.shown && where === 'menu'}
	<DropdownMenu.Separator />
	{#if view.blocked}
		<!-- An item, not a disabled one: arrow keys reach it, it reads at full opacity, and choosing it keeps the menu open. -->
		<DropdownMenu.Item
			data-desktop-notify="blocked"
			aria-label={t('shell_desktop_blocked_label')}
			onSelect={(event) => event.preventDefault()}
		>
			<BellOff class="size-4" />
			<span class="grid min-w-0">
				<span>{t('shell_desktop_notifications')}</span>
				<span class="text-muted-foreground text-xs">{t('shell_desktop_blocked')}</span>
			</span>
		</DropdownMenu.Item>
	{:else}
		<DropdownMenu.CheckboxItem bind:checked={() => view.checked, (next) => void changed(next)} data-desktop-notify="switch">
			<Bell class="size-4" />{t('shell_desktop_notifications')}
			<!-- The vendored indicator shows a check only when on; this word shows the state either way. -->
			<span data-desktop-notify-state class="text-muted-foreground ml-auto pl-2 text-xs">{view.checked ? t('common_on') : t('common_off')}</span>
		</DropdownMenu.CheckboxItem>
	{/if}
{:else if view.shown}
	<div class={SHEET_RULE}></div>
	{#if view.blocked}
		<p data-desktop-notify="blocked" class={cn(SHEET_ROW, 'hover:bg-transparent')}>
			<BellOff class="size-5 shrink-0" />
			<span class="grid min-w-0">
				<span>{t('shell_desktop_notifications')}</span>
				<span class="text-muted-foreground text-sm">{t('shell_desktop_blocked')}</span>
			</span>
		</p>
	{:else}
		<label data-desktop-notify="switch" class={SHEET_ROW}>
			<Bell class="size-5 shrink-0" />
			<span class="min-w-0 flex-1">{t('shell_desktop_notifications')}</span>
			<Switch bind:checked={() => view.checked, (next) => void changed(next)} />
		</label>
	{/if}
{/if}
