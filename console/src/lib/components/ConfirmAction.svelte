<script lang="ts">
	import Ban from '@lucide/svelte/icons/ban';
	import ShieldOff from '@lucide/svelte/icons/shield-off';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import { tick, untrack, type Component } from 'svelte';
	import ConfirmForm from '$lib/components/ConfirmForm.svelte';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import { confirmIsDestructive } from '$lib/confirm';
	import { confirmSettle, focusFallbackAfterClose } from '$lib/dialog-open';
	import * as AlertDialog from '@more-than-code/product-kit-web/alert-dialog';
	import { buttonVariants } from '@more-than-code/product-kit-web/button';

	type TypeToConfirm = {
		name: string;
		expected: string;
		label: string;
	};

	let {
		id,
		action,
		label,
		confirmLabel,
		message,
		hidden = [],
		typeToConfirm = null,
		rowLabel = null,
		disabled = false,
		closeOnFailure = false,
		messageClass = '',
		icon = null,
		failureFocusId = null,
		onSuccess,
		openRequest = 0,
		fallbackFocusId = null,
		showTrigger = true,
		triggerLabel = null,
		destructive: destructiveStyle = null,
		onSubmitting,
		pendingLabel = null
	}: {
		id: string;
		action: string;
		label: string;
		confirmLabel: string;
		message: string;
		hidden?: Array<{ name: string; value: string }>;
		/** Visible text the user must type. Nothing hidden carries `expected`. */
		typeToConfirm?: TypeToConfirm | null;
		/** Set on a table row. The trigger is then icon-only. */
		rowLabel?: string | null;
		/** The text trigger does not open. Row triggers ignore this. */
		disabled?: boolean;
		/** A failure closes the dialog instead of leaving it open over the page. */
		closeOnFailure?: boolean;
		messageClass?: string;
		/** Trigger icon. Defaults to one picked from the label. */
		icon?: Component | null;
		/** With `closeOnFailure`: focus and scroll to this notice after a failure. */
		failureFocusId?: string | null;
		/**
		 * Called on success with the submitted form. It runs even when the reload has removed this
		 * component (a row action), so the caller moves focus itself.
		 */
		onSuccess?: (form: FormData) => void | Promise<void>;
		/** A new value (a counter) opens it: the row's "⋯" menu asks for it. */
		openRequest?: number;
		/** Where focus goes when it closes and its own trigger is hidden or absent (the menu button). */
		fallbackFocusId?: string | null;
		/** False: no trigger of its own (a menu item opens it). */
		showTrigger?: boolean;
		/** The text trigger's accessible name when `label` alone is ambiguous (it should start with `label`). */
		triggerLabel?: string | null;
		/** The destructive style when the label alone does not say so (Turn off edge). Null: picked from the label. */
		destructive?: boolean | null;
		/** True while the confirmed post runs, then false: lets the caller show progress outside the dialog. */
		onSubmitting?: (active: boolean) => void;
		/** The confirm button's text while the post runs. */
		pendingLabel?: string | null;
	} = $props();

	let open = $state(false);
	// The row's "⋯" menu opens this by changing `openRequest`; closing returns focus to that menu button.
	let requestSeen = untrack(() => openRequest);
	$effect(() => {
		const request = openRequest;
		if (request === requestSeen) return;
		requestSeen = request;
		untrack(() => (open = true));
	});
	let openBefore = untrack(() => open);
	$effect(() => {
		const now = open;
		if (openBefore && !now) focusFallbackAfterClose(untrack(() => fallbackFocusId));
		openBefore = now;
	});
	let sawFailure = $state(false);
	let typed = $state('');
	// Set when a failure closes the dialog: its close focus goes to the notice instead of the trigger.
	let focusNoticeOnClose = false;

	function focusNotice(): boolean {
		const notice = failureFocusId ? document.getElementById(failureFocusId) : null;
		if (!notice) return false;
		notice.focus();
		notice.scrollIntoView({ block: 'nearest' });
		return true;
	}

	async function settle(resultType: string, form: FormData) {
		const next = confirmSettle({ open, sawFailure }, resultType, closeOnFailure, failureFocusId);
		focusNoticeOnClose = next.focusNotice === 'on-close';
		open = next.open;
		sawFailure = next.sawFailure;
		if (next.resetDraft) typed = '';
		if (next.outcome === 'success') await onSuccess?.(form);
		if (next.focusNotice === 'now') {
			await tick();
			focusNotice();
		}
	}

	function onCloseAutoFocus(event: Event) {
		if (!focusNoticeOnClose) return;
		focusNoticeOnClose = false;
		if (focusNotice()) event.preventDefault();
	}

	const destructive = $derived(destructiveStyle ?? confirmIsDestructive(label));

	function rowIcon(text: string): Component {
		if (/credential/i.test(text)) return ShieldOff;
		if (/remove/i.test(text)) return UserMinus;
		if (/delete/i.test(text)) return Trash2;
		return Ban;
	}

	const Icon = $derived(icon ?? rowIcon(rowLabel ?? label));
</script>

<AlertDialog.Root bind:open>
	{#if !showTrigger}
		<!-- Opened by a menu item. -->
	{:else if rowLabel}
		<RowAction label={rowLabel} icon={Icon} {destructive} {disabled}>
			{#snippet trigger(props)}
				<AlertDialog.Trigger {...props}>
					<Icon class="size-4" />
				</AlertDialog.Trigger>
			{/snippet}
		</RowAction>
	{:else}
		<AlertDialog.Trigger
			class={buttonVariants({ variant: destructive ? 'destructive' : 'outline', size: 'sm' })}
			disabled={disabled}
			aria-label={triggerLabel ?? undefined}
		>
			<Icon class="size-4" />
			{label}
		</AlertDialog.Trigger>
	{/if}
	<AlertDialog.Content {onCloseAutoFocus}>
		<AlertDialog.Header>
			<AlertDialog.Title>{confirmLabel}</AlertDialog.Title>
			<AlertDialog.Description class={messageClass}>{message}</AlertDialog.Description>
		</AlertDialog.Header>
		<ConfirmForm {id} {action} {confirmLabel} {destructive} {hidden} {typeToConfirm} bind:typed onSettled={settle} {onSubmitting} {pendingLabel}>
			{#snippet cancel()}
				<AlertDialog.Cancel type="button">Cancel</AlertDialog.Cancel>
			{/snippet}
		</ConfirmForm>
	</AlertDialog.Content>
</AlertDialog.Root>
