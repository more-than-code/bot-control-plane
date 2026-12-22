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
	import { tableUrl } from '$lib/table-url';

	let { data } = $props();

	const status = $derived(data.status);
	const unsupported = passkeyUnsupported();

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
			if (result.ok) return await reload('Confirmed with your passkey for 5 minutes.');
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
				return await reload(`Added passkey ${want}.`);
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
		void step(() => apiCall(fetch, `${PASSKEYS_PATH}/${encodeURIComponent(target.id)}`, { method: 'DELETE' }), `Removed passkey ${target.name}.`, () => (removing = null));
	}

	function requestRemoval() {
		void step(() => apiCall(fetch, `${PASSKEYS_PATH}/removal`, { method: 'POST', body: {} }), 'All your passkeys will be removed in 24 hours unless you cancel.', () => (removeAll = false));
	}

	function cancelRemoval() {
		void step(() => apiCall(fetch, `${PASSKEYS_PATH}/removal`, { method: 'DELETE' }), 'Cancelled. Your passkeys stay.', () => {});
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

	const columns: Column<Passkey>[] = [
		{ key: 'name', label: 'Name', class: 'whitespace-normal break-words' },
		{ key: 'added', label: 'Added' },
		{ key: 'used', label: 'Last used' },
		{ key: 'remove', label: 'Remove', srLabel: true }
	];
	const table = tableUrl('passkeys');
</script>

<svelte:head>
	<title>Passkeys · Deploybot</title>
</svelte:head>

<PageHeader title="Passkeys" />
<div class="grid gap-4">
	<p class="text-muted-foreground max-w-prose text-sm">
		A passkey is this device's Face ID, fingerprint or screen lock. Deploybot asks for it before it shows a saved secret value again, and
		before you add or remove a passkey. A check lasts 5 minutes.
	</p>

	{#if data.message}
		<Notice tone="error">{data.message}</Notice>
	{/if}
	{#if unsupported}
		<Notice tone="info">{unsupported}</Notice>
	{/if}
	{#if error}
		<div class="max-w-full min-w-0 break-words"><Notice tone="error">{error}</Notice></div>
	{/if}
	<p class={note ? 'text-sm' : 'sr-only'} role="status" aria-live="polite">{note}</p>

	{#if status}
		{#if status.removal}
			<Notice tone="warning">
				<div class="flex flex-wrap items-center gap-2">
					<span>All your passkeys will be removed on <LocalTime iso={status.removal.effective_at} />. If this was not you, cancel it.</span>
					<Button type="button" size="sm" variant="outline" disabled={busy} onclick={cancelRemoval}>Cancel removal</Button>
				</div>
			</Notice>
		{/if}

		<Card.Root>
			<!-- One column on a phone: the form goes under the title and text, at full width. -->
			<Card.Header class="max-sm:grid-cols-1!">
				<Card.Title><h2>Your passkeys</h2></Card.Title>
				<Card.Description>
					{#if count === 0}
						You have no passkey yet. Add one to show saved secret values again.
					{:else if checked && status.checked_until}
						Confirmed with your passkey until <LocalTime iso={status.checked_until} />.
					{:else}
						Adding another passkey or removing one needs a passkey check first.
					{/if}
				</Card.Description>
				<Card.Action class="max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-3 max-sm:mt-2 max-sm:justify-self-stretch">
					<form class="grid gap-2" onsubmit={onAdd}>
						<Label for="passkey-name">Name for a new passkey</Label>
						<div class="flex flex-wrap items-center gap-2">
							<Input
								id="passkey-name"
								class="min-w-0 flex-1"
								maxlength={PASSKEY_NAME_MAX}
								placeholder="Passkey"
								autocomplete="off"
								bind:value={name}
								onchange={() => void prepare()}
							/>
							<Button type="submit" disabled={busy || !canAdd}>Add a passkey</Button>
						</div>
						{#if count >= PASSKEY_MAX}
							<p class="text-muted-foreground text-sm">You have {PASSKEY_MAX} passkeys; remove one to add another.</p>
						{/if}
					</form>
				</Card.Action>
			</Card.Header>
			{#if count > 0}
				<Card.Content class="grid gap-4">
					{#if needsCheck}
						<div>
							<Button type="button" disabled={busy || unsupported != null} onclick={onCheck}>Confirm with passkey</Button>
						</div>
					{/if}
					<DataTable
						rows={status.passkeys}
						{columns}
						label="Your passkeys"
						empty="No passkeys."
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
								{#if row.last_used_at}<LocalTime iso={row.last_used_at} />{:else}Not yet{/if}
							{:else}
								<RowAction
									label="Remove {row.name}"
									icon={Trash2}
									disabled={busy}
									blockedReason={checked ? undefined : 'Confirm with your passkey first'}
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
				<Card.Title><h2>Recent activity</h2></Card.Title>
				<Card.Description>Passkeys added or removed and failed checks in the last 30 days.</Card.Description>
			</Card.Header>
			<Card.Content>
				{#if status.events.length === 0}
					<p class="text-muted-foreground text-sm">Nothing in the last 30 days.</p>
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
				<Card.Title><h2>If something is wrong</h2></Card.Title>
				<Card.Description>
					Sign out everywhere ends every console session of yours, this one included. If you lost every passkey, ask to remove them all:
					that happens after 24 hours, and until then any of your console sessions can cancel it.
				</Card.Description>
			</Card.Header>
			<Card.Content class="flex flex-wrap gap-2">
				<Button type="button" variant="outline" disabled={busy} onclick={() => (signOutAll = true)}>Sign out everywhere</Button>
				{#if count > 0 && !status.removal}
					<Button type="button" variant="outline" disabled={busy} onclick={() => (removeAll = true)}>Remove all passkeys in 24 hours</Button>
				{/if}
			</Card.Content>
		</Card.Root>
	{/if}
</div>

<AlertDialog.Root open={removing != null} onOpenChange={(open) => !open && (removing = null)}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title class="break-words">Remove passkey {removing?.name}?</AlertDialog.Title>
			<AlertDialog.Description>That device can no longer confirm for you on Deploybot. You can add it again later.</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer>
			<AlertDialog.Cancel type="button" disabled={busy}>Cancel</AlertDialog.Cancel>
			<Button type="button" variant="destructive" disabled={busy} onclick={removeOne}>Remove</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>

<AlertDialog.Root bind:open={removeAll}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title>Remove all your passkeys in 24 hours?</AlertDialog.Title>
			<AlertDialog.Description>
				Use this only if you lost every passkey. Each of your console sessions shows the request in the bell, and any of them can cancel it.
				After 24 hours you can add a new passkey.
			</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer>
			<AlertDialog.Cancel type="button" disabled={busy}>Cancel</AlertDialog.Cancel>
			<Button type="button" variant="destructive" disabled={busy} onclick={requestRemoval}>Remove in 24 hours</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>

<AlertDialog.Root bind:open={signOutAll}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title>Sign out everywhere?</AlertDialog.Title>
			<AlertDialog.Description>Every console session of yours ends, this one included. Connected apps keep working; revoke them in Connected apps.</AlertDialog.Description>
		</AlertDialog.Header>
		<AlertDialog.Footer>
			<AlertDialog.Cancel type="button" disabled={busy}>Cancel</AlertDialog.Cancel>
			<Button type="button" disabled={busy} onclick={signOutEverywhere}>Sign out everywhere</Button>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
