<script lang="ts">
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import Ban from '@lucide/svelte/icons/ban';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import { untrack } from 'svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { FormDialog } from '@more-than-code/product-kit-web/form-dialog';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { Invite, InviteRole, Member } from '$lib/api-types';
	import AddMemberForm from './AddMemberForm.svelte';
	import { formDialogOutcome, nextFormDialog, nextInviteSecret, type DialogOutcome } from '$lib/dialog-open';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import { toastMemberAdded } from '$lib/success-toast';
	import Link from '@lucide/svelte/icons/link';
	import UserCog from '@lucide/svelte/icons/user-cog';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import * as Select from '@more-than-code/product-kit-web/select';

	let {
		members,
		omitted,
		truncated,
		canAdmin,
		canOwner,
		currentUserId,
		message,
		invites = [],
		invitesOmitted = 0,
		invitesTruncated = false,
		invitesMessage = null,
		inviteUrl = null,
		inviteRole = null,
		inviteMessage = null,
		addMemberMessage = null
	}: {
		members: Member[];
		omitted: number;
		truncated: boolean;
		canAdmin: boolean;
		canOwner: boolean;
		currentUserId: string | null;
		message: string | null;
		invites?: Invite[];
		invitesOmitted?: number;
		invitesTruncated?: boolean;
		invitesMessage?: string | null;
		inviteUrl?: string | null;
		inviteRole?: InviteRole | null;
		inviteMessage?: string | null;
		/** The addMember failure message, shown in the Add member dialog. */
		addMemberMessage?: string | null;
	} = $props();

	// An added email waits for the Add member dialog to finish closing, like the image and health toasts.
	let pendingAdded = $state<string | null>(null);

	function onAddMemberClosed() {
		const email = pendingAdded;
		pendingAdded = null;
		if (email) toastMemberAdded(email);
	}

	let open = $state(untrack(() => inviteMessage != null || inviteUrl != null));
	let sawFailure = $state(untrack(() => inviteMessage != null));
	let shownUrl = $state<string | null>(untrack(() => inviteUrl));
	let seenUrl = $state<string | null>(untrack(() => inviteUrl));

	$effect.pre(() => {
		const next = nextInviteSecret(untrack(() => ({ open, sawFailure, shownUrl, seenUrl })), {
			inviteUrl,
			failed: inviteMessage != null,
			open
		});
		if (next.open !== open) open = next.open;
		if (next.sawFailure !== sawFailure) sawFailure = next.sawFailure;
		if (next.shownUrl !== shownUrl) shownUrl = next.shownUrl;
		if (next.seenUrl !== seenUrl) seenUrl = next.seenUrl;
	});

	function settle(outcome: DialogOutcome) {
		const next = nextFormDialog({ open, sawFailure }, outcome);
		open = next.open;
		sawFailure = next.sawFailure;
	}

	/** Revoked wins, then expired, then used up. An unreadable expiry is not shown as active. */
	function inviteStatus(invite: Invite): 'active' | 'expired' | 'used up' | 'revoked' {
		if (invite.revoked_at) return 'revoked';
		const expires = Date.parse(invite.expires_at);
		if (Number.isNaN(expires) || expires <= Date.now()) return 'expired';
		if (invite.uses >= invite.max_uses) return 'used up';
		return 'active';
	}

	const successors = $derived(members.filter((member) => member.role !== 'owner'));
	let ownerId = $state(untrack(() => successors[0]?.user_id ?? ''));
	const ownerLabel = $derived.by(() => {
		const member = successors.find((item) => item.user_id === ownerId);
		return member ? `${member.name} (${member.email})` : '';
	});

	$effect(() => {
		const current = ownerId;
		if (successors.length > 0 && !successors.some((member) => member.user_id === current)) {
			ownerId = successors[0]?.user_id ?? '';
		}
	});
	const columns = $derived<Column<Member>[]>([
		{ key: 'name', label: 'Name', class: 'whitespace-normal break-words' },
		{ key: 'email', label: 'Email', class: 'whitespace-normal break-words' },
		// Blank where the Access column's role select already shows it: a stacked phone row leaves the field out.
		{ key: 'role', label: 'Role', value: (member) => (canAdmin && member.role !== 'owner' ? '' : member.role) },
		{ key: 'joined', label: 'Joined' },
		// Blank for the owner, who has no controls: a stacked phone row leaves the field out.
		...(canAdmin ? [{ key: 'access', label: 'Access', class: 'whitespace-normal', value: (member: Member) => (member.role === 'owner' ? '' : member.role) }] : [])
	]);
	const memberTable = tableUrl('members');
	const inviteTable = tableUrl('invites');
	const inviteColumns = $derived<Column<Invite>[]>([
		{ key: 'role', label: 'Role' },
		{ key: 'created_by', label: 'Created by' },
		{ key: 'expires', label: 'Expires' },
		{ key: 'uses', label: 'Uses' },
		{ key: 'status', label: 'Status' },
		{ key: 'revoke', label: 'Revoke', srLabel: true }
	]);
</script>

{#if message}
	<Notice tone="error">{message}</Notice>
{/if}
{#if omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{omitted} more {omitted === 1 ? 'row' : 'rows'} left out.</p>
{/if}
{#if truncated}
	<p class="text-muted-foreground mb-2 text-sm">More items not shown</p>
{/if}
<PageHeader level={2} title="Members">
	{#snippet actions()}
		{#if canAdmin}
			<FormDialog id="add-member" label="Add member" title="Add member" description="Add a person to this project by email." failed={addMemberMessage != null} onCloseComplete={onAddMemberClosed}>
				{#snippet children(settle, cancel)}
					<AddMemberForm
						action={actionUrlFrom(page.url, 'addMember')}
						error={addMemberMessage}
						onAdded={(email) => (pendingAdded = email)}
						onSettled={settle}
						{cancel}
					/>
				{/snippet}
			</FormDialog>
		{/if}
	{/snippet}
</PageHeader>
<DataTable
	rows={members}
	{columns}
	label="Members"
	empty="No members returned."
	rowKey={(member) => member.user_id}
	pageSize={25}
	bind:page={() => memberTable.page, (next) => (memberTable.page = next)}
>
	{#snippet cell(member, column)}
		{#if column.key === 'name'}
			{member.name}
			{#if member.user_id === currentUserId}
				<span class="text-muted-foreground text-sm">(you)</span>
			{/if}
		{:else if column.key === 'email'}
			{member.email}
		{:else if column.key === 'role'}
			{member.role}
		{:else if column.key === 'joined'}
			<LocalTime iso={member.created_at} />
		{:else if member.role !== 'owner'}
			<!-- Inline below sm, so the stacked row's "Access" label sits beside the select. -->
			<div class="flex flex-wrap items-end gap-2 max-sm:inline-flex max-sm:align-middle">
				<form method="POST" action={actionUrlFrom(page.url, 'changeRole')} class="flex flex-wrap items-end gap-2" use:enhance>
					<Input type="hidden" name="user_id" value={member.user_id} />
					<Label class="sr-only" for="member-role-{member.user_id}">Role for {member.email}</Label>
					<Select.Root type="single" name="role" value={member.role === 'admin' ? 'admin' : 'viewer'}>
						<Select.Trigger id="member-role-{member.user_id}" class="w-28">
							<Select.Value />
						</Select.Trigger>
						<Select.Content>
							<Select.Item value="admin">admin</Select.Item>
							<Select.Item value="viewer">viewer</Select.Item>
						</Select.Content>
					</Select.Root>
					<RowAction type="submit" label="Change role {member.email}" icon={UserCog} />
				</form>
				<ConfirmAction
					id="remove-member-{member.user_id}"
					action={actionUrlFrom(page.url, 'removeMember')}
					label="Remove"
					confirmLabel="Remove"
					icon={UserMinus}
					destructive
					message="Remove {member.email} from this project?"
					hidden={[{ name: 'user_id', value: member.user_id }]}
					rowLabel="Remove {member.email}"
				/>
			</div>
		{/if}
	{/snippet}
</DataTable>

{#if canAdmin}
	{#if invitesMessage}
		<Notice tone="error">{invitesMessage}</Notice>
	{/if}
	{#if invitesOmitted > 0}
		<p class="text-muted-foreground mb-2 text-sm">{invitesOmitted} more {invitesOmitted === 1 ? 'row' : 'rows'} left out.</p>
	{/if}
	{#if invitesTruncated}
		<p class="text-muted-foreground mb-2 text-sm">More items not shown</p>
	{/if}
	<PageHeader level={2} title="Pending invites" headingId="invites-heading" class="mt-6">
		{#snippet actions()}
			<Dialog.Root bind:open>
				<Dialog.Trigger class={buttonVariants()}>
					<Link class="size-4" />
					Invite link
				</Dialog.Trigger>
				<Dialog.Content>
					<Dialog.Header>
						<Dialog.Title>Invite link</Dialog.Title>
						{#if shownUrl && inviteRole}
							<Dialog.Description>
								Anyone with this link can join as {inviteRole} until it expires. It won't be shown again.
							</Dialog.Description>
						{:else}
							<Dialog.Description>Create a link that lets someone join this project.</Dialog.Description>
						{/if}
					</Dialog.Header>
					{#if shownUrl && inviteRole}
						<div class="grid gap-3" translate="no">
							<p class="text-muted-foreground text-sm">Invite link</p>
							<p class="font-mono text-sm break-all">{shownUrl}</p>
							<div class="flex flex-wrap items-center gap-2">
								<CopyButton value={shownUrl} label="Copy invite link" />
								<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>Close</Dialog.Close>
							</div>
						</div>
					{:else}
						<form
							method="POST"
							action={actionUrlFrom(page.url, 'createInvite')}
							class="grid gap-3"
							use:enhance={() => {
								return async ({ result, update }) => {
									await update();
									if (result.type === 'success') {
										open = true;
										sawFailure = false;
										return;
									}
									settle(formDialogOutcome(result.type));
								};
							}}
						>
							{#if inviteMessage}
								<Notice tone="error">{inviteMessage}</Notice>
							{/if}
							<div class="grid gap-1.5">
								<Label for="invite-role">Role</Label>
								<Select.Root type="single" name="role" value="viewer">
									<Select.Trigger id="invite-role" class="w-full">
										<Select.Value />
									</Select.Trigger>
									<Select.Content>
										<Select.Item value="viewer">viewer</Select.Item>
										<Select.Item value="admin">admin</Select.Item>
									</Select.Content>
								</Select.Root>
							</div>
							<div class="grid gap-1.5">
								<Label for="invite-expiry">Expiry</Label>
								<Select.Root type="single" name="expires_in_sec" value="604800">
									<Select.Trigger id="invite-expiry" class="w-full">
										<Select.Value />
									</Select.Trigger>
									<Select.Content>
										<Select.Item value="86400">1 day</Select.Item>
										<Select.Item value="604800">7 days</Select.Item>
										<Select.Item value="2592000">30 days</Select.Item>
									</Select.Content>
								</Select.Root>
							</div>
							<div class="grid gap-1.5">
								<Label for="invite-uses">Uses</Label>
								<Select.Root type="single" name="max_uses" value="1">
									<Select.Trigger id="invite-uses" class="w-full">
										<Select.Value />
									</Select.Trigger>
									<Select.Content>
										<Select.Item value="1">1</Select.Item>
										<Select.Item value="5">5</Select.Item>
										<Select.Item value="25">25</Select.Item>
									</Select.Content>
								</Select.Root>
							</div>
							<div class="flex flex-wrap items-center gap-2">
								<Button type="submit">Create invite link</Button>
								<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>Cancel</Dialog.Close>
							</div>
						</form>
					{/if}
				</Dialog.Content>
			</Dialog.Root>
		{/snippet}
	</PageHeader>
	<DataTable
		rows={invites}
		columns={inviteColumns}
		label="Pending invites"
		empty="No pending invites."
		rowKey={(invite) => invite.id}
		pageSize={25}
		bind:page={() => inviteTable.page, (next) => (inviteTable.page = next)}
	>
		{#snippet cell(invite, column)}
			{#if column.key === 'role'}
				{invite.role}
			{:else if column.key === 'created_by'}
				{invite.created_by}
			{:else if column.key === 'expires'}
				<LocalTime iso={invite.expires_at} />
			{:else if column.key === 'uses'}
				{invite.uses}/{invite.max_uses}
			{:else if column.key === 'status'}
				{inviteStatus(invite)}
			{:else if !invite.revoked_at}
				<ConfirmAction
					id="revoke-invite-{invite.id}"
					action={actionUrlFrom(page.url, 'revokeInvite')}
					label="Revoke"
					confirmLabel="Revoke"
					icon={Ban}
					destructive
					message="Revoke this invite link? It will stop working."
					hidden={[{ name: 'invite_id', value: invite.id }]}
					rowLabel="Revoke invite {invite.id}"
				/>
			{/if}
		{/snippet}
	</DataTable>
{/if}

{#if canOwner}
	<Card.Root class="mt-4">
		<Card.Header>
			<Card.Title>Transfer ownership</Card.Title>
		</Card.Header>
		<Card.Content>
			<form method="POST" action={actionUrlFrom(page.url, 'transfer')} class="grid gap-3" use:enhance>
				{#if successors.length === 0}
					<p class="text-muted-foreground text-sm">Add another member before transferring ownership.</p>
				{:else}
					<div class="grid gap-1.5">
						<Label for="new-owner">New owner</Label>
						<Select.Root type="single" name="user_id" bind:value={ownerId} required>
							<Select.Trigger id="new-owner" class="w-full">
								<Select.Value placeholder="Choose a member">{ownerLabel}</Select.Value>
							</Select.Trigger>
							<Select.Content>
								{#each successors as member (member.user_id)}
									<Select.Item value={member.user_id}>{member.name} ({member.email})</Select.Item>
								{/each}
							</Select.Content>
						</Select.Root>
					</div>
					<div>
						<Button type="submit">Transfer ownership</Button>
					</div>
				{/if}
			</form>
		</Card.Content>
	</Card.Root>
{/if}
