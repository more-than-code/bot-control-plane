<script lang="ts">
	import { enhance } from '$lib/forms';
	import Plus from '@lucide/svelte/icons/plus';
	import { untrack } from 'svelte';
	import { HandleField } from '@more-than-code/product-kit-web/handle-field';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { suggestHandle, type HandleRefusal, type NewOrgDraft } from '$lib/org-handle';
	import { focusFallbackAfterClose, nextFormDialog, startSubmit, submitResultStep, type DialogOutcome } from '$lib/dialog-open';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';

	/** New organization (spec-new-org §2): any signed-in user may create one and becomes its owner. */
	let {
		action,
		failed = false,
		message = null,
		showTrigger = true,
		openRequest = 0,
		fallbackFocusId = null,
		ownResult = false,
		draft = null
	}: {
		action: string;
		failed?: boolean;
		message?: string | null;
		/** False: no button of its own (the header's Org ▾ menu opens it). */
		showTrigger?: boolean;
		/** A new value (a counter) opens the dialog. */
		openRequest?: number;
		/** Where focus goes when the dialog closes and its own trigger is hidden. */
		fallbackFocusId?: string | null;
		/**
		 * True when a failure should stay in this dialog instead of becoming the page's `form` (the header posts to
		 * `/projects`, and the `/projects` page shares its `form` with New project). A success still follows the redirect.
		 */
		ownResult?: boolean;
		/** What a link filled in: the dialog opens with it once, and the person still taps Create. */
		draft?: NewOrgDraft | null;
	} = $props();

	let open = $state(untrack(() => failed || draft != null));
	let sawFailure = $state(untrack(() => failed));

	$effect(() => {
		const next = nextFormDialog(untrack(() => ({ open, sawFailure })), failed ? 'failure' : 'idle');
		open = next.open;
		sawFailure = next.sawFailure;
	});

	// The failure message of an `ownResult` post.
	let ownMessage = $state<string | null>(null);
	const shownMessage = $derived(ownResult ? ownMessage : failed ? message : null);
	// The unique name fills itself from the name until the person edits it (docs/spec-org-names.md, "Console").
	let name = $state(untrack(() => draft?.name ?? ''));
	let handle = $state(untrack(() => draft?.handle ?? ''));
	let suggested = untrack(() => suggestHandle(draft?.name ?? ''));
	/** The link's note shows until the dialog closes. */
	let filled = $state(untrack(() => draft != null));
	let handleError = $state<HandleRefusal | null>(null);
	function followName() {
		const next = suggestHandle(name);
		if (handle === suggested) handle = next;
		suggested = next;
	}
	// Counts the closes, so an answer that arrives after its dialog was closed shows nothing on the next one.
	let closes = 0;
	function clearDraft() {
		closes++;
		name = handle = suggested = '';
		filled = false;
		handleError = null;
		ownMessage = null;
	}
	// A second submit while the first is pending, or while a success redirect navigates, is ignored.
	let saving = $state(false);

	// The header menu opens this by changing `openRequest`; closing returns focus to that menu's trigger.
	let requestSeen = untrack(() => openRequest);
	$effect(() => {
		const request = openRequest;
		if (request === requestSeen) return;
		requestSeen = request;
		untrack(() => {
			ownMessage = null;
			open = true;
		});
	});
	let openBefore = untrack(() => open);
	$effect(() => {
		const now = open;
		if (openBefore && !now) {
			untrack(clearDraft);
			focusFallbackAfterClose(untrack(() => fallbackFocusId));
		}
		openBefore = now;
	});

	function settle(outcome: DialogOutcome) {
		const next = nextFormDialog({ open, sawFailure }, outcome);
		open = next.open;
		sawFailure = next.sawFailure;
	}
</script>

<Dialog.Root bind:open>
	{#if showTrigger}
		<Dialog.Trigger class={buttonVariants({ variant: 'outline' })}>
			<Plus class="size-4" />
			{t('shell_new_org')}
		</Dialog.Trigger>
	{/if}
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>{t('shell_new_org')}</Dialog.Title>
			<Dialog.Description id="org-name-help">{t('shell_new_org_help')}</Dialog.Description>
		</Dialog.Header>
		<form
			method="POST"
			{action}
			class="grid gap-3"
			use:enhance={({ cancel }) => {
				const start = startSubmit(saving);
				saving = start.saving;
				if (start.cancel) {
					cancel();
					return;
				}
				const closesBefore = closes;
				return async ({ result, update }) => {
					const data = result.type === 'failure' ? (result.data as { message?: unknown; handleError?: HandleRefusal } | undefined) : undefined;
					const step = submitResultStep({
						type: result.type,
						ownResult,
						message: data?.message,
						fallback: t('shell_org_failed')
					});
					saving = step.saving;
					if (closes === closesBefore) {
						handleError = data?.handleError ?? null;
						// A refused unique name shows under its box, not above the form as well.
						ownMessage = handleError ? null : step.ownMessage;
					}
					if (!step.update) return;
					await update();
					if (step.settle) settle(step.settle);
				};
			}}
		>
			{#if filled}
				<Notice tone="info">{t('shell_org_filled')}</Notice>
			{/if}
			{#if shownMessage}
				<Notice tone="error"><MessageText text={shownMessage} /></Notice>
			{/if}
			<Label class="grid gap-1.5" for="org-name">
				{t('common_name')}
				<Input id="org-name" name="name" bind:value={name} oninput={followName} required maxlength={80} autocomplete="off" aria-describedby="org-name-help" />
			</Label>
			<HandleField name="handle" label={t('oset_handle')} bind:value={handle} error={handleError} />
			<div class="flex flex-wrap items-center gap-2">
				<Button type="submit" disabled={saving}>{t('common_create')}</Button>
				<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('common_cancel')}</Dialog.Close>
			</div>
		</form>
	</Dialog.Content>
</Dialog.Root>
