<script lang="ts">
	import { invalidate } from '$app/navigation';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import * as AlertDialog from '@more-than-code/product-kit-web/alert-dialog';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import MessageText from '$lib/components/MessageText.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { apiCall, failureMessage } from '$lib/api';
	import {
		PASSKEYS_PATH,
		PASSKEY_MAX,
		PASSKEY_NAME_MAX,
		apiStep,
		checkCurrent,
		eventText,
		passkeyName,
		passkeyUnsupported,
		prepareAdd,
		prepareCheck,
		preparedFresh,
		runAdd,
		runCheck,
		type Passkey,
		type Prepared
	} from '$lib/passkey';
	import { t, textParts } from '$lib/i18n';
	import { tableUrl } from '$lib/table-url';

	let { data } = $props();

	const status = $derived(data.status);
	const unsupported = $derived(passkeyUnsupported());

	// The check lasts 5 minutes; the page reads the clock again every 15 seconds.
	let now = $state(Date.now());
	$effect(() => {
		const timer = setInterval(() => (now = Date.now()), 15_000);
		return () => clearInterval(timer);
	});
	const checked = $derived(status != null && checkCurrent(status, now));
	const count = $derived(status?.passkeys.length ?? 0);
	const needsCheck = $derived(count > 0 && !checked);
	const canAdd = $derived(status != null && unsupported == null && count < PASSKEY_MAX && (status.can_add === 'now' || checked));

	let busy = $state(false);
	let error = $state('');
	let note = $state('');
	let name = $state('');

	// One prepared ceremony at a time (the API keeps one per session): a check while one is needed, else an add.
	let preparedCheck: Prepared<PublicKeyCredentialRequestOptions> | null = null;
	let preparedAdd: (Prepared<PublicKeyCredentialCreationOptions> & { name: string }) | null = null;

	async function prepare() {
		if (unsupported != null || status == null || busy) return;
		try {
			if (needsCheck) {
				preparedAdd = null;
				if (!preparedFresh(preparedCheck)) preparedCheck = await prepareCheck();
			} else if (canAdd) {
				preparedCheck = null;
				const want = passkeyName(name);
				if (!preparedFresh(preparedAdd) || preparedAdd?.name !== want) preparedAdd = { ...(await prepareAdd(want)), name: want };
			}
		} catch {
			// The tap prepares again and shows what went wrong.
		}
	}

	$effect(() => {
		void needsCheck;
		void canAdd;
		void prepare();
	});

	async function reload(message = '') {
		note = message;
		await invalidate('app:passkeys');
	}

	async function onCheck() {
		error = '';
		let ready = preparedFresh(preparedCheck) ? preparedCheck : null;
		preparedCheck = null;
		busy = true;
		try {
			if (!ready) ready = await prepareCheck();
			const result = await runCheck(ready);
			if (result.ok) return await reload(t('pkpage_confirmed'));
			if (result.code === undefined) preparedCheck = ready;
			error = result.message;
		} catch (err) {
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}

	async function onAdd(event: SubmitEvent) {
		event.preventDefault();
		error = '';
		const want = passkeyName(name);
		let ready = preparedFresh(preparedAdd) && preparedAdd?.name === want ? preparedAdd : null;
		preparedAdd = null;
		busy = true;
		try {
			if (!ready) ready = { ...(await prepareAdd(want)), name: want };
			const result = await runAdd(ready);
			if (result.ok) {
				name = '';
				return await reload(t('pkpage_added_note', { name: want }));
			}
			if (result.code === undefined) preparedAdd = ready;
			error = result.message;
		} catch (err) {
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}

	// The passkey the Remove dialog asks about, or null.
	let removing = $state<Passkey | null>(null);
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

	function removeOne() {
		const target = removing;
		if (!target) return;
		void step(() => apiCall(fetch, `${PASSKEYS_PATH}/${encodeURIComponent(target.id)}`, { method: 'DELETE' }), t('pkpage_removed_note', { name: target.name }), () => (removing = null));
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
		if (result.ok) window.location.assign('/signin');
		else error = result.message;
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

<PageHeader title={t('shell_passkeys')} />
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
					{:else if checked && status.checked_until}
						{#each textParts('pkpage_confirmed_until') as part, index (index)}{#if part.name}<LocalTime iso={status.checked_until} />{:else}{part.text}{/if}{/each}
					{:else}
						{t('pkpage_needs_check')}
					{/if}
				</Card.Description>
				<Card.Action class="grid gap-3 max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-3 max-sm:mt-2 max-sm:justify-self-stretch">
					{#if needsCheck}
						<div>
							<Button type="button" disabled={busy || unsupported != null} onclick={onCheck}>{t('passkey_confirm')}</Button>
						</div>
					{/if}
					<form class="grid gap-2" onsubmit={onAdd}>
						<Label for="passkey-name">{t('pkpage_name')}</Label>
						<div class="flex flex-wrap items-center gap-2">
							<Input
								id="passkey-name"
								class="min-w-0 flex-1"
								maxlength={PASSKEY_NAME_MAX}
								placeholder={t('pkpage_default_name')}
								autocomplete="off"
								bind:value={name}
								onchange={() => void prepare()}
							/>
							<Button type="submit" disabled={busy || !canAdd}>{t('passkey_add')}</Button>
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
									blockedReason={checked ? undefined : t('pkpage_confirm_first')}
									onclick={() => (removing = row)}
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

<AlertDialog.Root open={removing != null} onOpenChange={(open) => !open && (removing = null)}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title class="break-words">{t('pkpage_remove_title', { name: removing?.name ?? '' })}</AlertDialog.Title>
			<AlertDialog.Description>{t('pkpage_remove_about')}</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer>
			<AlertDialog.Cancel type="button" disabled={busy}>{t('common_cancel')}</AlertDialog.Cancel>
			<Button type="button" variant="destructive" disabled={busy} onclick={removeOne}>{t('common_remove')}</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>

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
