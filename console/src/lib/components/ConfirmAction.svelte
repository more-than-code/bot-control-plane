<script lang="ts">
	import { tick, untrack, type Component, type Snippet } from 'svelte';
	import ConfirmForm from '$lib/components/ConfirmForm.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import { confirmSettle, focusFallbackAfterClose } from '$lib/dialog-open';
	import { confirmSubmitDisabled } from '$lib/confirm';
	import { t } from '$lib/i18n';
	import { PasskeyStep } from '$lib/passkey-step.svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';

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
		icon: Icon,
		failureFocusId = null,
		onSuccess,
		openRequest = 0,
		fallbackFocusId = null,
		showTrigger = true,
		triggerLabel = null,
		destructive,
		onSubmitting,
		pendingLabel = null,
		passkeyNeeds = null,
		passkeyIfSet = false,
		details: more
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
		/** Trigger icon. */
		icon: Component;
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
		/** The destructive style: anything that deletes, removes, revokes or turns something off. */
		destructive: boolean;
		/** True while the confirmed post runs, then false: lets the caller show progress outside the dialog. */
		onSubmitting?: (active: boolean) => void;
		/** The confirm button's text while the post runs. */
		pendingLabel?: string | null;
		/** Set when the API asks for a passkey check first. Said to someone without a passkey. */
		passkeyNeeds?: string | null;
		/** With `passkeyNeeds`: someone who has no passkey is not asked for one (deleting, api-v1 v1.122). */
		passkeyIfSet?: boolean;
		/** More under the message, such as the list of what will be deleted. */
		details?: Snippet;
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
	let form = $state<HTMLFormElement | null>(null);
	let submitting = $state(false);
	// A new one each time it opens, so a check that ran out or was refused is asked for again.
	let step = $state.raw<PasskeyStep | null>(null);
	$effect(() => {
		if (!open || passkeyNeeds == null) return;
		const next = new PasskeyStep();
		step = next;
		void next.start();
	});
	const passkeySkipped = $derived(passkeyIfSet && step?.passkeys === 0);
	const passkeyBlocks = $derived(passkeyNeeds != null && !passkeySkipped && (step == null || step.waiting || !step.ready));

	/** From the tap. A dialog closed while the browser prompt was open posts nothing. */
	async function passkeyGuard(): Promise<boolean> {
		const current = step;
		if (current == null || passkeyBlocks) return false;
		if (passkeySkipped) return true;
		return (await current.pass()) && open && step === current;
	}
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
</script>

{#if !showTrigger}
	<!-- Opened by a menu item. -->
{:else if rowLabel}
	<RowAction label={rowLabel} icon={Icon} {destructive} {disabled}>
		{#snippet trigger(props)}
			<button {...props} type="button" aria-haspopup="dialog" aria-expanded={open} onclick={() => (open = true)}>
				<Icon class="size-4" />
			</button>
		{/snippet}
	</RowAction>
{:else}
	<Button
		variant={destructive ? 'destructive' : 'outline'}
		size="sm"
		{disabled}
		aria-label={triggerLabel ?? undefined}
		aria-haspopup="dialog"
		aria-expanded={open}
		onclick={() => (open = true)}
	>
		<Icon class="size-4" />
		{label}
	</Button>
{/if}
<!-- No `busy`: it would lock Cancel and Escape, and a post can take over a minute (a policy apply waits 80 s).
     The person may close the dialog while it runs and see the page's own progress note. -->
<Confirm
	bind:open
	title={confirmLabel}
	{message}
	confirmLabel={submitting && pendingLabel ? pendingLabel : confirmLabel}
	cancelLabel={t('common_cancel')}
	{destructive}
	confirmDisabled={submitting || passkeyBlocks || confirmSubmitDisabled(typed, typeToConfirm?.expected ?? null)}
	holdOutside
	onconfirm={() => form?.requestSubmit()}
	{onCloseAutoFocus}
>
	{#snippet details()}
		{@render more?.()}
		<ConfirmForm {id} {action} {hidden} {typeToConfirm} bind:typed bind:form bind:submitting guard={passkeyNeeds == null ? null : passkeyGuard} onSettled={settle} {onSubmitting} />
		{#if passkeyNeeds != null && step && !passkeySkipped}
			<PasskeyNote {step} busy={submitting} asks={t('bstore_asks_passkey')} needs={passkeyNeeds} />
		{/if}
	{/snippet}
</Confirm>
