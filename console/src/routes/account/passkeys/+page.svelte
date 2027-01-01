<script lang="ts">
	import { invalidate } from '$app/navigation';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import * as AlertDialog from '@more-than-code/product-kit-web/alert-dialog';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import { accountTrail } from '$lib/account-trail';
	import MessageText from '$lib/components/MessageText.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { apiCall, failureMessage } from '$lib/api';
	import {
		PASSKEYS_PATH,
		PASSKEY_MAX,
		PASSKEY_NAME_MAX,
		apiStep,
		eventText,
		passkeyName,
		passkeyUnsupported,
		prepareAdd,
		preparePrompt,
		preparedFresh,
		runAdd,
		type Passkey,
		type Prepared,
		type PromptAction
	} from '$lib/passkey';
	import { confirmStep } from '$lib/passkey-gate';
	import { t, textParts } from '$lib/i18n';
	import { forgetTab } from '$lib/switch-account';
	import { tableUrl } from '$lib/table-url';

	let { data } = $props();

	const status = $derived(data.status);
	const unsupported = $derived(passkeyUnsupported());

	const count = $derived(status?.passkeys.length ?? 0);
	const canAdd = $derived(status != null && unsupported == null && count < PASSKEY_MAX);

	let busy = $state(false);
	let error = $state('');
	let note = $state('');
	let name = $state('');

	// The prompt that adds a passkey, prepared before the tap. A further passkey first needs an answer from one there is,
	// so it takes two taps: `confirmed` is between them.
	let prepared: (Prepared<PublicKeyCredentialCreationOptions> & { name: string }) | null = null;
	let confirmed = $state(false);

	async function prepare() {
		if (!canAdd || count > 0 || busy) return;
		const want = passkeyName(name);
		if (preparedFresh(prepared) && prepared?.name === want) return;
		try {
			prepared = { ...(await prepareAdd(want)), name: want };
		} catch {
			// The tap prepares again and shows what went wrong.
		}
	}

	$effect(() => {
		void canAdd;
		void prepare();
	});

	async function reload(message = '') {
		note = message;
		await invalidate('app:passkeys');
	}

	/** A step on a passkey asks for one each time. */
	function ask(title: string, message: string, confirmLabel: string, action: PromptAction, target = '', destructive = false) {
		return confirmStep({ title, message, confirmLabel, destructive, prepare: () => preparePrompt(action, target) });
	}

	/** The first tap for a further passkey: one there is confirms, and the next tap makes the new one. */
	async function confirmAdd(want: string) {
		const credential = await ask(t('pkpage_add_title', { name: want }), t('pkpage_add_about'), t('passkey_confirm'), 'add_passkey');
		if (!credential) return;
		busy = true;
		try {
			prepared = { ...(await prepareAdd(want, credential)), name: want };
			confirmed = true;
			note = t('pkpage_add_next');
		} catch (err) {
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}

	async function onAdd(event: SubmitEvent) {
		event.preventDefault();
		error = '';
		note = '';
		const want = passkeyName(name);
		let ready = preparedFresh(prepared) && prepared?.name === want ? prepared : null;
		if (count > 0 && !(confirmed && ready)) {
			confirmed = false;
			return confirmAdd(want);
		}
		prepared = null;
		busy = true;
		try {
			if (!ready) ready = { ...(await prepareAdd(want)), name: want };
			const result = await runAdd(ready);
			if (result.ok) {
				name = '';
				confirmed = false;
				return await reload(t('pkpage_added_note', { name: want }));
			}
			// The person closed the browser's prompt: the same one works for the next tap.
			if (result.code === undefined) prepared = ready;
			else confirmed = false;
			error = result.message;
		} catch (err) {
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}

	let removeAll = $state(false);
	let signOutAll = $state(false);

	async function step(call: () => Promise<unknown>, done: string, close: () => void) {
		error = '';
		busy = true;
		const result = await apiStep(call);
		busy = false;
		close();
		if (result.ok) await reload(done);
		else error = result.message;
	}

	async function removeOne(target: Passkey) {
		error = '';
		const credential = await ask(t('pkpage_remove_title', { name: target.name }), t('pkpage_remove_about'), t('common_remove'), 'remove_passkey', target.id, true);
		if (!credential) return;
		await step(
			() => apiCall(fetch, `${PASSKEYS_PATH}/${encodeURIComponent(target.id)}`, { method: 'DELETE', body: { credential } }),
			t('pkpage_removed_note', { name: target.name }),
			() => {}
		);
	}

	function requestRemoval() {
		void step(() => apiCall(fetch, `${PASSKEYS_PATH}/removal`, { method: 'POST', body: {} }), t('pkpage_removal_note'), () => (removeAll = false));
	}

	function cancelRemoval() {
		void step(() => apiCall(fetch, `${PASSKEYS_PATH}/removal`, { method: 'DELETE' }), t('pkpage_cancelled_note'), () => {});
	}

	async function signOutEverywhere() {
		error = '';
		busy = true;
		const result = await apiStep(() => apiCall(fetch, '/v1/me/sessions/signout-all', { method: 'POST', body: {} }));
		busy = false;
		signOutAll = false;
		if (result.ok) {
			forgetTab();
			window.location.assign('/signin');
		} else error = result.message;
	}

	const columns = $derived<Column<Passkey>[]>([
		{ key: 'name', label: t('common_name'), class: 'whitespace-normal break-words' },
		{ key: 'added', label: t('omember_added') },
		{ key: 'used', label: t('app_last_used') },
		{ key: 'remove', label: t('common_remove'), srLabel: true }
	]);
	const table = tableUrl('passkeys');
</script>

<svelte:head>
	<title>{t('shell_passkeys')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_passkeys')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('shell_passkeys') })} />{/snippet}
</PageHeader>
<div class="grid gap-4">
	<p class="text-muted-foreground max-w-prose text-sm">
		{t('pkpage_about')}
	</p>

	{#if data.message}
		<Notice tone="error"><MessageText text={data.message} /></Notice>
	{/if}
	{#if unsupported}
		<Notice tone="info">{unsupported}</Notice>
	{/if}
	{#if error}
		<div class="max-w-full min-w-0 break-words"><Notice tone="error"><MessageText text={error} /></Notice></div>
	{/if}
	<p class={note ? 'text-sm' : 'sr-only'} role="status" aria-live="polite">{note}</p>

	{#if status}
		{#if status.removal}
			<Notice tone="warning">
				<div class="flex flex-wrap items-center gap-2">
					<span>{#each textParts('pkpage_removal') as part, index (index)}{#if part.name}<LocalTime iso={status.removal.effective_at} />{:else}{part.text}{/if}{/each}</span>
					<Button type="button" size="sm" variant="outline" disabled={busy} onclick={cancelRemoval}>{t('pkpage_cancel_removal')}</Button>
				</div>
			</Notice>
		{/if}

		<Card.Root>
			<!-- One column on a phone: the form goes under the title and text, at full width. -->
			<Card.Header class="max-sm:grid-cols-1!">
				<Card.Title><h2>{t('pkpage_yours')}</h2></Card.Title>
				<Card.Description>
					{#if count === 0}
						{t('pkpage_none')}
					{:else}
						{t('pkpage_needs_check')}
					{/if}
				</Card.Description>
				<Card.Action class="grid gap-3 max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-3 max-sm:mt-2 max-sm:justify-self-stretch">
					<form class="grid gap-2" onsubmit={onAdd}>
						<Label for="passkey-name">{t('pkpage_name')}</Label>
						<div class="flex flex-wrap items-center gap-2">
							<Input
								id="passkey-name"
								class="min-w-0 flex-1"
								maxlength={PASSKEY_NAME_MAX}
								placeholder={t('pkpage_default_name')}
								autocomplete="off"
								readonly={confirmed}
								bind:value={name}
								onchange={() => void prepare()}
							/>
							<Button type="submit" disabled={busy || !canAdd}>{t(confirmed ? 'pkpage_add_now' : 'passkey_add')}</Button>
						</div>
						{#if count >= PASSKEY_MAX}
							<p class="text-muted-foreground text-sm">{t('pkpage_max', { max: PASSKEY_MAX })}</p>
						{/if}
					</form>
				</Card.Action>
			</Card.Header>
			{#if count > 0}
				<Card.Content>
					<DataTable
						rows={status.passkeys}
						{columns}
						label={t('pkpage_yours')}
						empty={t('pkpage_empty')}
						rowKey={(row) => row.id}
						pageSize={25}
						bind:page={() => table.page, (next) => (table.page = next)}
					>
						{#snippet cell(row, column)}
							{#if column.key === 'name'}
								{row.name}
							{:else if column.key === 'added'}
								<LocalTime iso={row.created_at} />
							{:else if column.key === 'used'}
								{#if row.last_used_at}<LocalTime iso={row.last_used_at} />{:else}{t('pkpage_not_yet')}{/if}
							{:else}
								<RowAction
									label={t('hsvc_remove_name', { name: row.name })}
									icon={Trash2}
									disabled={busy}
									onclick={() => void removeOne(row)}
								/>
							{/if}
						{/snippet}
					</DataTable>
				</Card.Content>
			{/if}
		</Card.Root>

		<Card.Root>
			<Card.Header>
				<Card.Title><h2>{t('pkpage_activity')}</h2></Card.Title>
				<Card.Description>{t('pkpage_activity_about')}</Card.Description>
			</Card.Header>
			<Card.Content>
				{#if status.events.length === 0}
					<p class="text-muted-foreground text-sm">{t('pkpage_activity_none')}</p>
				{:else}
					<ul class="grid gap-1 text-sm">
						{#each status.events as event (event.at + event.action + event.name)}
							<li class="flex flex-wrap gap-x-2">
								<span class="text-muted-foreground"><LocalTime iso={event.at} /></span>
								<span class="min-w-0 break-words">{eventText(event)}</span>
							</li>
						{/each}
					</ul>
				{/if}
			</Card.Content>
		</Card.Root>

		<Card.Root>
			<Card.Header>
				<Card.Title><h2>{t('pkpage_wrong')}</h2></Card.Title>
				<Card.Description>
					{t('pkpage_wrong_about')}
				</Card.Description>
			</Card.Header>
			<Card.Content class="flex flex-wrap gap-2">
				<Button type="button" variant="outline" disabled={busy} onclick={() => (signOutAll = true)}>{t('pkpage_sign_out')}</Button>
				{#if count > 0 && !status.removal}
					<Button type="button" variant="outline" disabled={busy} onclick={() => (removeAll = true)}>{t('pkpage_remove_all')}</Button>
				{/if}
			</Card.Content>
		</Card.Root>
	{/if}
</div>

<AlertDialog.Root bind:open={removeAll}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title>{t('pkpage_remove_all_title')}</AlertDialog.Title>
			<AlertDialog.Description>
				{t('pkpage_remove_all_about')}
			</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer>
			<AlertDialog.Cancel type="button" disabled={busy}>{t('common_cancel')}</AlertDialog.Cancel>
			<Button type="button" variant="destructive" disabled={busy} onclick={requestRemoval}>{t('pkpage_remove_all_button')}</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>

<AlertDialog.Root bind:open={signOutAll}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title>{t('pkpage_sign_out_title')}</AlertDialog.Title>
			<AlertDialog.Description>{t('pkpage_sign_out_about')}</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer>
			<AlertDialog.Cancel type="button" disabled={busy}>{t('common_cancel')}</AlertDialog.Cancel>
			<Button type="button" disabled={busy} onclick={signOutEverywhere}>{t('pkpage_sign_out')}</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
