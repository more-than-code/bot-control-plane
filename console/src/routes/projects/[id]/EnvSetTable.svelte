<script lang="ts">
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { enhance } from '$lib/forms';
	import { afterNavigate, invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { tick } from 'svelte';
	import Eye from '@lucide/svelte/icons/eye';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
	import Lock from '@lucide/svelte/icons/lock';
	import Pencil from '@lucide/svelte/icons/pencil';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import type { EnvSet, EnvSetKey } from '$lib/api-types';
	import { t } from '$lib/i18n';
	import { envKeyLink, envLinkNote, envRowActions, type EnvKeyLink } from '$lib/env-generate';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { DataTable, type Column, type Sort } from '@more-than-code/product-kit-web/data-table';
	import EnvAddVariablesDialog from './EnvAddVariablesDialog.svelte';
	import EnvRegenerateDialog from './EnvRegenerateDialog.svelte';
	import EnvRevealDialog from './EnvRevealDialog.svelte';
	import EnvShowValueDialog from './EnvShowValueDialog.svelte';
	import EnvValueEditor from './EnvValueEditor.svelte';
	import {
		editValueField,
		envDomId,
		envSetKeyCount,
		failureMessage,
		focusAfterEditSave,
		focusIsFree,
		initialEnvSetPanel,
		isCancelKey,
		keyWrapParts,
		madeSecretNote,
		rowEditErrorText,
		savedVariablesNote,
		rowEditFailed,
		secretEditRefusal,
		toggleEnvSet,
		type RowEdit
	} from './env-set-panel';

	let {
		set,
		putAction,
		deleteAction,
		deleteSetAction,
		makeSecretAction,
		mergeAction,
		revealAction,
		regenerateAction = '',
		mergeError = null,
		onAction = () => {}
	}: {
		set: EnvSet;
		putAction: string;
		deleteAction: string;
		deleteSetAction: string;
		makeSecretAction: string;
		mergeAction: string;
		/** revealEnvKey (api-v1 v1.27 item 3): the show-once dialog posts it. */
		revealAction: string;
		/** regenerateEnvKey (api-v1 v1.54): the Regenerate dialog posts it. Empty hides Regenerate. */
		regenerateAction?: string;
		/** An Add variables (paste) failure for this set, shown on that dialog's Paste several tab. */
		mergeError?: string | null;
		/** Another env action ran here (save, add, make secret, delete): the card clears "Saved env set …". */
		onAction?: () => void;
	} = $props();

	// The panel's one status line ("Made {KEY} secret.", "Added {KEY}.", "Saved {KEY}."). Local only:
	// the text comes from the submitted key, so it does not depend on reloaded data.
	let statusNote = $state('');

	// The row's trigger is gone by now (the row reloaded as secret), so the table moves focus.
	async function afterMakeSecret(form: FormData) {
		onAction();
		say(madeSecretNote(String(form.get('keys'))));
		await tick();
		document.getElementById(domId('status'))?.focus();
	}

	// An icon-only copy shows "Copied" on the button itself; a failure goes to the status line, in place of
	// `statusNote`, until a copy works or something else is said.
	let copyFailed = $state(false);
	const shownNote = $derived(copyFailed ? t('common_copy_failed') : statusNote);

	function say(note: string) {
		copyFailed = false;
		statusNote = note;
	}

	function copyResult(copied: boolean) {
		copyFailed = !copied;
	}

	// The key whose saved value the Show value dialog shows after a passkey check (api-v1 v1.81), or null.
	let showKey = $state<string | null>(null);

	async function afterShow(key: string) {
		showKey = null;
		await tick();
		document.getElementById(domId('show', key))?.focus();
	}

	// The key whose generated value the reveal dialog shows once, or null. The value itself stays in that dialog.
	let revealKey = $state<string | null>(null);

	function showOnce(key: string) {
		revealKey = key;
	}

	// The row reloads without Reveal once; focus goes to the row's Edit button.
	async function afterReveal(key: string) {
		revealKey = null;
		await invalidateAll();
		await tick();
		const target = document.getElementById(domId('edit', key)) ?? document.getElementById(domId('status'));
		target?.focus();
	}

	// The key the Regenerate dialog is for, or null (api-v1 v1.54). The new value stays in that dialog.
	let regenKey = $state<string | null>(null);

	async function afterRegenerate(key: string, changed: boolean) {
		regenKey = null;
		if (changed) {
			onAction();
			await invalidateAll();
		}
		await tick();
		const target = document.getElementById(domId('regenerate', key)) ?? document.getElementById(domId('status'));
		target?.focus();
	}

	// Collapse hides the table. It does not clear an edit in progress.
	let panel = $state(initialEnvSetPanel());

	// An agent's deep link (api-v1 v1.54: env.set, env.key, env.do) opens this set, highlights the key's row and says
	// there which button to use, or why the link's key or action is not available. It never presses a button and never
	// focuses one (a stray Enter on Reveal once would use up the only reveal): focus goes to the note. Read once, when
	// the table mounts: a reload after a save (same URL) must not pull focus back to the row.
	let followed = $state.raw<{ link: EnvKeyLink; keys: EnvSetKey[] } | null>(null);
	const linkNote = $derived(followed && envLinkNote(followed.link, followed.keys));
	const linkKey = $derived(followed?.link.key ?? null);
	// The link's row, or null when the set has no such key: the note then sits above the table.
	const linkRow = $derived(set.keys.some((item) => item.key === linkKey) ? linkKey : null);
	let linkFollowed = false;
	// After the navigation, not in an effect: the router scrolls to the link's #env-sets anchor once the page has mounted.
	afterNavigate(() => {
		if (linkFollowed) return;
		linkFollowed = true;
		const link = envKeyLink(page.url.searchParams);
		if (!link || link.set !== set.name) return;
		panel = { ...panel, open: true };
		followed = { link, keys: set.keys };
		// A macrotask: the router has queued its focus reset, which also goes to the anchor, just before this callback.
		void tick().then(() =>
			setTimeout(() => {
				const note = document.getElementById(domId('link'));
				note?.scrollIntoView({ block: 'center' });
				note?.focus();
			})
		);
	});
	// One row at a time is in edit state; Edit on another row replaces it.
	let edit = $state<RowEdit>(null);
	let plainDraft = $state('');

	const tableId = $derived(`env-table-${set.name}`);
	// Several sets share the Settings tab, so each keeps its sort in the page, not the URL; none keeps the API's order.
	let sort = $state<Sort>(null);
	const columns = $derived<Column<EnvSetKey>[]>([
		{ key: 'key', label: t('editor_key'), value: (item) => item.key, sortable: true, class: 'whitespace-normal' },
		{ key: 'value', label: t('value_label'), class: 'max-w-md whitespace-normal' },
		{ key: 'kind', label: t('value_kind'), value: kindText, sortable: true },
		{ key: 'actions', label: t('common_actions'), srLabel: true, class: 'whitespace-normal' }
	]);

	function kindText(item: EnvSetKey): string {
		return item.is_secret ? t('envset_secret') : t('envset_plain');
	}

	function domId(part: string, key = ''): string {
		return envDomId(set.name, part, key);
	}

	function focusById(target: string) {
		document.getElementById(target)?.focus();
	}

	async function startEdit(item: EnvSetKey) {
		edit = { key: item.key, error: '', retype: false };
		plainDraft = editValueField(item).value;
		await tick();
		focusById(domId('value', item.key));
	}

	async function cancelEdit(key: string) {
		edit = null;
		plainDraft = '';
		await tick();
		focusById(domId('edit', key));
	}

	function onRowKeydown(key: string) {
		return (event: KeyboardEvent) => {
			if (!isCancelKey(event)) return;
			event.preventDefault();
			void cancelEdit(key);
		};
	}

	function clearRowError() {
		if (edit && edit.error !== '') edit = { ...edit, error: '', retype: false };
	}

	async function showRowError(key: string, message: string, retype: boolean) {
		edit = rowEditFailed(edit, key, message, retype);
		await tick();
		focusById(domId('value', key));
	}

	function saveEdit(item: EnvSetKey) {
		return ({ formData, formElement, cancel }: { formData: FormData; formElement: HTMLFormElement; cancel: () => void }) => {
			// An empty secret would replace the stored value with nothing: refuse before sending.
			const refused = secretEditRefusal(item, String(formData.get('value') ?? ''));
			if (refused) {
				cancel();
				void showRowError(item.key, refused, false);
				return;
			}
			say('');
			onAction();
			return async ({ update, result }: { update: () => Promise<void>; result: { type: string; data?: unknown } }) => {
				const input = document.getElementById(domId('value', item.key));
				// A typed secret is not kept in the page after it is sent.
				if (item.is_secret && input instanceof HTMLInputElement) input.value = '';
				if (result.type === 'failure') {
					// Stay in edit state; the message (never the value) shows under the input.
					await showRowError(item.key, failureMessage(result), item.is_secret);
					return;
				}
				if (result.type !== 'redirect') {
					await update();
					return;
				}
				say(t('envset_saved_key', { key: item.key }));
				// Leave edit state only once the reloaded value is there, so the old one does not flash.
				const savedRow = formElement.closest('tr');
				await update();
				// A late result must not pull focus away from where the user has moved since.
				const free = focusIsFree(document.activeElement, document.body, savedRow);
				if (edit?.key === item.key) {
					edit = null;
					plainDraft = '';
				}
				await tick();
				if (free) focusById(focusAfterEditSave(set.name, set.keys.map((row) => row.key), item.key));
			};
		};
	}
</script>

<div class="grid gap-2">
	<div class="flex flex-wrap items-center justify-between gap-2">
		<Button
			type="button"
			variant="ghost"
			class="h-auto min-w-0 justify-start whitespace-normal text-left"
			aria-expanded={panel.open}
			aria-controls={tableId}
			onclick={() => {
				panel = toggleEnvSet(panel);
				say('');
			}}
		>
			{#if panel.open}
				<ChevronDown aria-hidden="true" />
			{:else}
				<ChevronRight aria-hidden="true" />
			{/if}
			<span class="break-all font-medium">{set.name}</span>
			<span class="text-muted-foreground">{envSetKeyCount(set.keys.length)}</span>
		</Button>
		<div class="flex flex-wrap items-center gap-2">
			<EnvAddVariablesDialog
				setName={set.name}
				existingKeys={set.keys.filter((row) => !row.needs_value).map((row) => row.key)}
				secretPlaceholders={set.keys.filter((row) => row.needs_value && row.is_secret).map((row) => row.key)}
				plainPlaceholders={set.keys.filter((row) => row.needs_value && !row.is_secret).map((row) => row.key)}
				addAction={putAction}
				{mergeAction}
				{mergeError}
				onAdded={(key) => {
					onAction();
					say(t('envset_added_key', { key }));
					panel = { ...panel, open: true };
				}}
				onGenerated={showOnce}
				onMerged={() => {
					onAction();
					say(savedVariablesNote(set.name));
					panel = { ...panel, open: true };
				}}
			/>
			<ConfirmAction
				id="delete-env-{set.name}"
				action={deleteSetAction}
				label={t('catalog_delete')}
				triggerLabel={t('envset_delete_set', { set: set.name })}
				confirmLabel={t('catalog_delete')}
				icon={Trash2}
				destructive
				message={t('envset_delete_set_confirm', { set: set.name })}
				onSuccess={onAction}
				closeOnFailure
				failureFocusId="settings-error"
				hidden={[{ name: 'set', value: set.name }]}
			/>
		</div>
	</div>
	<p id={domId('status')} role="status" tabindex="-1" class={shownNote ? 'text-sm break-all rounded-md focus-visible:ring-3 focus-visible:ring-ring' : 'sr-only'}>{shownNote}</p>
	{#snippet linkMessage()}
		{#if linkNote}
			<div id={domId('link')} tabindex="-1" class={['max-w-full min-w-0 rounded-md break-words focus-visible:ring-3 focus-visible:ring-ring', linkRow !== null && 'mt-1.5']} data-env-link>
				<Notice tone={linkNote.tone}>{linkNote.text}</Notice>
			</div>
		{/if}
	{/snippet}
	{#if linkRow === null}{@render linkMessage()}{/if}
	<!-- Below sm each key is a stacked row with a Sort button: the key, its value and kind, the actions (spec-console-phone §3.3). -->
	<div id={tableId} class="grid gap-3" hidden={!panel.open}>
		<DataTable rows={set.keys} {columns} label={t('envset_table', { set: set.name })} empty={t('envset_empty')} rowKey={(item) => item.key} activeKey={linkRow} bind:sort>
			{#snippet cell(item, column)}
				{@const editingRow = edit?.key === item.key}
				{#if column.key === 'key'}
					<!-- Wraps after an underscore (<wbr>); only a part wider than the cap breaks inside. -->
					<span class="inline-block max-w-full font-mono break-words sm:max-w-48">{#each keyWrapParts(item.key) as part, i}{#if i > 0}<wbr />{/if}{part}{/each}</span>
					{#if item.key === linkRow}{@render linkMessage()}{/if}
				{:else if column.key === 'value' && editingRow}
					<!-- Escape cancels the edit from the input or from Save and Cancel. -->
					<div class="min-w-0" role="presentation" onkeydown={onRowKeydown(item.key)}>
						<EnvValueEditor
							{item}
							inputId={domId('value', item.key)}
							errorId={domId('value-error', item.key)}
							formId={domId('edit-form', item.key)}
							error={rowEditErrorText(edit)}
							bind:draft={plainDraft}
							onInput={clearRowError}
						/>
					</div>
				{:else if column.key === 'value'}
					{#if item.is_secret}
						<span class="font-mono text-sm">
							<span class="sr-only">{t('envset_secret_preview')}</span>
							<span class="select-none" aria-hidden="true">{item.preview ?? ''}</span>
						</span>
					{:else}
						<!-- Wraps at spaces and hyphens first; only a token wider than the column breaks inside. -->
						<span class="font-mono text-sm [overflow-wrap:anywhere]">{item.value ?? ''}</span>
					{/if}
				{:else if column.key === 'kind'}
					<div class="flex flex-wrap items-center gap-1">
						<Badge variant="outline">{kindText(item)}</Badge>
						{#if item.needs_value}
							<!-- api-v1 v1.27 item 4: a placeholder; a deploy that uses it is refused until it has a value. -->
							<Badge id={domId('needs', item.key)} variant="secondary">{t('envset_needs_value')}</Badge>
						{/if}
					</div>
				{:else if editingRow}
					<div role="presentation" onkeydown={onRowKeydown(item.key)}>
						<form
							id={domId('edit-form', item.key)}
							method="POST"
							action={putAction}
							class="flex flex-wrap items-center gap-2"
							aria-label={t(item.is_secret ? 'envset_edit_form_secret' : 'envset_edit_form_plain', { key: item.key, set: set.name })}
							use:enhance={saveEdit(item)}
						>
							<Input type="hidden" name="set" value={set.name} />
							<Input type="hidden" name="key" value={item.key} />
							<Button type="submit" size="sm" aria-label={t('envset_save_key', { key: item.key })}>{t('common_save')}</Button>
							<Button type="button" variant="outline" size="sm" aria-label={t('envset_cancel_key', { key: item.key })} onclick={() => cancelEdit(item.key)}>{t('common_cancel')}</Button>
						</form>
					</div>
				{:else}
					{@const rowActions = envRowActions(item)}
					<div class="flex flex-wrap items-center gap-1">
						<RowAction
							id={domId('edit', item.key)}
							label={t('envset_edit', { key: item.key })}
							icon={Pencil}
							describedBy={item.needs_value ? domId('needs', item.key) : undefined}
							onclick={() => startEdit(item)}
						/>
						{#if rowActions.revealOnce}
							<RowAction id={domId('reveal', item.key)} label={t('envset_reveal', { key: item.key })} icon={Eye} onclick={() => showOnce(item.key)} />
						{/if}
						{#if rowActions.showValue}
							<RowAction id={domId('show', item.key)} label={t('envset_show', { key: item.key })} icon={KeyRound} onclick={() => (showKey = item.key)} />
						{/if}
						{#if rowActions.regenerate && regenerateAction}
							<RowAction id={domId('regenerate', item.key)} label={t('envset_regenerate', { key: item.key })} icon={RotateCcw} onclick={() => (regenKey = item.key)} />
						{/if}
						{#if !item.is_secret}
							<CopyButton value={item.value ?? ''} label={t('envset_copy', { key: item.key })} tip={t('envset_copy', { key: item.key })} iconOnly onResult={copyResult} />
						{/if}
						{#if !item.is_secret}
							<!-- `label` stays fixed so a key name such as DELETE_ME never makes it destructive. -->
							<ConfirmAction
								id={domId('make-secret', item.key)}
								action={makeSecretAction}
								label={t('envset_make_secret')}
								rowLabel={t('envset_make_secret_key', { key: item.key })}
								icon={Lock}
								confirmLabel={t('envset_make_secret')}
								destructive={false}
								message={t('envset_make_secret_confirm', { key: item.key })}
								messageClass="max-w-full min-w-0 break-words"
								closeOnFailure
								failureFocusId="settings-error"
								onSuccess={afterMakeSecret}
								hidden={[
									{ name: 'set', value: set.name },
									{ name: 'keys', value: item.key }
								]}
							/>
						{/if}
						<ConfirmAction
							id={domId('delete', item.key)}
							action={deleteAction}
							label={t('envset_delete_key', { key: item.key })}
							rowLabel={t('envset_delete_key', { key: item.key })}
							confirmLabel={t('catalog_delete')}
							icon={Trash2}
							destructive
							message={t('envset_delete_key_confirm', { key: item.key, set: set.name })}
							onSuccess={onAction}
							closeOnFailure
							failureFocusId="settings-error"
							hidden={[
								{ name: 'set', value: set.name },
								{ name: 'key', value: item.key }
							]}
						/>
					</div>
				{/if}
			{/snippet}
		</DataTable>
	</div>
	<EnvRevealDialog setName={set.name} {revealKey} action={revealAction} onClose={afterReveal} />
	<EnvShowValueDialog setName={set.name} {showKey} action={revealAction} onClose={afterShow} />
	<EnvRegenerateDialog setName={set.name} {regenKey} usedBy={set.used_by} action={regenerateAction} onClose={afterRegenerate} />
</div>
