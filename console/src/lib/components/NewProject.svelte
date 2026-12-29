<script lang="ts">
	import { enhance } from '$lib/forms';
	import Plus from '@lucide/svelte/icons/plus';
	import { untrack } from 'svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t } from '$lib/i18n';
	import { focusFallbackAfterClose, formDialogOutcome, nextFormDialog, type DialogOutcome } from '$lib/dialog-open';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';

	let {
		action,
		failed,
		message = null,
		orgs = [],
		showTrigger = true,
		openRequest = 0,
		fallbackFocusId = null,
		ownResult = false
	}: {
		action: string;
		failed: boolean;
		message?: string | null;
		/**
		 * Organizations the caller may create a project in (owner or admin). One is posted as is; several
		 * get a choice. None posts no org, and the API picks the caller's only org or asks for one.
		 */
		orgs?: Array<{ id: string; name: string }>;
		/** False: no button of its own (the header's Project ▾ menu opens it). */
		showTrigger?: boolean;
		/** A new value (a counter) opens the dialog. */
		openRequest?: number;
		/** Where focus goes when the dialog closes and its own trigger is hidden. */
		fallbackFocusId?: string | null;
		/**
		 * True when the action is on another route (the header posts to `/projects`): a failure stays in this dialog
		 * instead of becoming the current page's `form`. A success still follows the redirect to the new project.
		 */
		ownResult?: boolean;
	} = $props();

	// Create is off while the project is being created and its page opens.
	let saving = $state(false);

	let orgId = $state(untrack(() => (orgs.length === 1 ? orgs[0].id : '')));
	const orgName = $derived(orgs.find((org) => org.id === orgId)?.name ?? null);

	let open = $state(untrack(() => failed));
	let sawFailure = $state(untrack(() => failed));

	$effect(() => {
		const next = nextFormDialog(untrack(() => ({ open, sawFailure })), failed ? 'failure' : 'idle');
		open = next.open;
		sawFailure = next.sawFailure;
	});

	// The failure message of an `ownResult` post.
	let ownMessage = $state<string | null>(null);
	const shownMessage = $derived(ownResult ? ownMessage : failed ? message : null);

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
		if (openBefore && !now) focusFallbackAfterClose(untrack(() => fallbackFocusId));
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
		<Dialog.Trigger class={buttonVariants()}>
			<Plus class="size-4" />
			{t('shell_new_project')}
		</Dialog.Trigger>
	{/if}
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>{t('shell_new_project')}</Dialog.Title>
			<Dialog.Description>{orgs.length === 1 && orgName ? t('shell_new_project_help_org', { org: orgName }) : t('shell_new_project_help')}</Dialog.Description>
		</Dialog.Header>
		<form
			method="POST"
			{action}
			class="grid gap-3"
			use:enhance={() => {
				saving = true;
				return async ({ result, update }) => {
					try {
						if (ownResult && result.type === 'failure') {
							const data = result.data as { message?: unknown } | undefined;
							ownMessage = typeof data?.message === 'string' ? data.message : t('shell_project_failed');
							return;
						}
						ownMessage = null;
						await update();
						settle(formDialogOutcome(result.type));
					} finally {
						saving = false;
					}
				};
			}}
		>
			{#if shownMessage}
				<Notice tone="error"><MessageText text={shownMessage} /></Notice>
			{/if}
			{#if orgs.length === 1}
				<Input type="hidden" name="org_id" value={orgId} />
			{:else if orgs.length > 1}
				<Label class="grid min-w-0 gap-1.5" for="project-org">
					{t('common_organization')}
					<Select.Root type="single" name="org_id" bind:value={orgId} required>
						<Select.Trigger id="project-org" class="w-full min-w-0"><span class="truncate">{orgName ?? t('shell_choose_org')}</span></Select.Trigger>
						<Select.Content class="max-w-[calc(100vw-2rem)]">
							{#each orgs as org (org.id)}
								<Select.Item value={org.id} label={org.name}><span class="min-w-0 break-words whitespace-normal">{org.name}</span></Select.Item>
							{/each}
						</Select.Content>
					</Select.Root>
				</Label>
			{/if}
			<Label class="grid gap-1.5" for="project-name">
				{t('shell_project_name')}
				<Input id="project-name" name="name" required maxlength={80} autocomplete="off" />
			</Label>
			<div class="flex flex-wrap items-center gap-2">
				<Button type="submit" disabled={saving}>{t('shell_create_project')}</Button>
				<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('common_cancel')}</Dialog.Close>
			</div>
		</form>
	</Dialog.Content>
</Dialog.Root>
