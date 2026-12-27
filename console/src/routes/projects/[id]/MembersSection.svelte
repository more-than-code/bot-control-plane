<script lang="ts">
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import Ban from '@lucide/svelte/icons/ban';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import { t } from '$lib/i18n';
	import { roleName } from '$lib/roles';
	import MessageText from '$lib/components/MessageText.svelte';
	import { untrack } from 'svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { Avatar } from '@more-than-code/product-kit-web/account-menu';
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
	function inviteStatus(invite: Invite): 'active' | 'expired' | 'used_up' | 'revoked' {
		if (invite.revoked_at) return 'revoked';
		const expires = Date.parse(invite.expires_at);
		if (Number.isNaN(expires) || expires <= Date.now()) return 'expired';
		if (invite.uses >= invite.max_uses) return 'used_up';
		return 'active';
	}

	const successors = $derived(members.filter((member) => member.role !== 'owner'));
	let ownerId = $state('');
	const newOwner = $derived(successors.find((member) => member.user_id === ownerId));
	const columns = $derived<Column<Member>[]>([
		{ key: 'name', label: t('common_name'), class: 'whitespace-normal break-words' },
		{ key: 'email', label: t('member_email'), class: 'whitespace-normal break-words' },
		// Blank where the Access column's role select already shows it: a stacked phone row leaves the field out.
		{ key: 'role', label: t('member_role'), value: (member) => (canAdmin && member.role !== 'owner' ? '' : roleName(member.role)) },
		{ key: 'joined', label: t('member_joined') },
		// Blank for the owner, who has no controls: a stacked phone row leaves the field out.
		...(canAdmin ? [{ key: 'access', label: t('member_access'), class: 'whitespace-normal', value: (member: Member) => (member.role === 'owner' ? '' : roleName(member.role)) }] : [])
	]);
	// The closed selects show these labels; the forms post the values.
	const roles = $derived([
		{ value: 'viewer', label: t('role_viewer') },
		{ value: 'admin', label: t('role_admin') }
	]);
	const expiries = $derived([
		{ value: '86400', label: t('invite_days', { count: 1 }) },
		{ value: '604800', label: t('invite_days', { count: 7 }) },
		{ value: '2592000', label: t('invite_days', { count: 30 }) }
	]);
	const memberTable = tableUrl('members');
	const inviteTable = tableUrl('invites');
	const inviteColumns = $derived<Column<Invite>[]>([
		{ key: 'role', label: t('member_role') },
		{ key: 'created_by', label: t('invite_created_by') },
		{ key: 'expires', label: t('invite_expires') },
		{ key: 'uses', label: t('invite_uses') },
		{ key: 'status', label: t('common_status') },
		{ key: 'revoke', label: t('invite_revoke'), srLabel: true }
	]);
</script>

{#if message}
	<div id="members-error" tabindex="-1" class="mb-4 max-w-full min-w-0 break-words rounded-md focus-visible:ring-3 focus-visible:ring-ring">
		<Notice tone="error"><MessageText text={message} /></Notice>
	</div>
{/if}
{#if omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: omitted })}</p>
{/if}
{#if truncated}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>
{/if}
<PageHeader level={2} title={t('perm_members')}>
	{#snippet actions()}
		{#if canAdmin}
			<FormDialog id="add-member" label={t('member_add')} title={t('member_add')} description={t('member_add_project_about')} failed={addMemberMessage != null} onCloseComplete={onAddMemberClosed}>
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
	label={t('perm_members')}
	empty={t('member_none')}
	rowKey={(member) => member.user_id}
	pageSize={25}
	bind:page={() => memberTable.page, (next) => (memberTable.page = next)}
>
	{#snippet cell(member, column)}
		{#if column.key === 'name'}
			<span class="flex min-w-0 items-center gap-2">
				<Avatar name={member.name} src={member.avatar_url} />
				<span class="min-w-0">
					{member.name}
					{#if member.user_id === currentUserId}
						<span class="text-muted-foreground text-sm">{t('member_you')}</span>
					{/if}
				</span>
			</span>
		{:else if column.key === 'email'}
			{member.email}
		{:else if column.key === 'role'}
			{roleName(member.role)}
		{:else if column.key === 'joined'}
			<LocalTime iso={member.created_at} />
		{:else if member.role !== 'owner'}
			<!-- Inline below sm, so the stacked row's "Access" label sits beside the select. -->
			<div class="flex flex-wrap items-end gap-2 max-sm:inline-flex max-sm:align-middle">
				<form method="POST" action={actionUrlFrom(page.url, 'changeRole')} class="flex flex-wrap items-end gap-2" use:enhance>
					<Input type="hidden" name="user_id" value={member.user_id} />
					<Label class="sr-only" for="member-role-{member.user_id}">{t('member_role_for', { email: member.email })}</Label>
					<Select.Root type="single" name="role" items={roles} value={member.role === 'admin' ? 'admin' : 'viewer'}>
						<Select.Trigger id="member-role-{member.user_id}" class="w-28">
							<Select.Value />
						</Select.Trigger>
						<Select.Content>
							<Select.Item value="admin">{t('role_admin')}</Select.Item>
							<Select.Item value="viewer">{t('role_viewer')}</Select.Item>
						</Select.Content>
					</Select.Root>
					<RowAction type="submit" label={t('member_change_role', { email: member.email })} icon={UserCog} />
				</form>
				<ConfirmAction
					id="remove-member-{member.user_id}"
					action={actionUrlFrom(page.url, 'removeMember')}
					label={t('common_remove')}
					confirmLabel={t('common_remove')}
					icon={UserMinus}
					destructive
					message={t('member_remove_project_confirm', { email: member.email })}
					hidden={[{ name: 'user_id', value: member.user_id }]}
					rowLabel={t('member_remove_row', { email: member.email })}
				/>
			</div>
		{/if}
	{/snippet}
</DataTable>

{#if canAdmin}
	{#if invitesMessage}
		<Notice tone="error"><MessageText text={invitesMessage} /></Notice>
	{/if}
	{#if invitesOmitted > 0}
		<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: invitesOmitted })}</p>
	{/if}
	{#if invitesTruncated}
		<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>
	{/if}
	<PageHeader level={2} title={t('invite_pending')} headingId="invites-heading" class="mt-6">
		{#snippet actions()}
			<Dialog.Root bind:open>
				<Dialog.Trigger class={buttonVariants()}>
					<Link class="size-4" />
					{t('invite_link')}
				</Dialog.Trigger>
				<Dialog.Content>
					<Dialog.Header>
						<Dialog.Title>{t('invite_link')}</Dialog.Title>
						{#if shownUrl && inviteRole}
							<Dialog.Description>
								{t('invite_once', { role: roleName(inviteRole) })}
							</Dialog.Description>
						{:else}
							<Dialog.Description>{t('invite_about')}</Dialog.Description>
						{/if}
					</Dialog.Header>
					{#if shownUrl && inviteRole}
						<div class="grid gap-3" translate="no">
							<p class="text-muted-foreground text-sm">{t('invite_link')}</p>
							<p class="font-mono text-sm break-all">{shownUrl}</p>
							<div class="flex flex-wrap items-center gap-2">
								<CopyButton value={shownUrl} label={t('invite_copy')} />
								<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('run_close')}</Dialog.Close>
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
								<Notice tone="error"><MessageText text={inviteMessage} /></Notice>
							{/if}
							<div class="grid gap-1.5">
								<Label for="invite-role">{t('member_role')}</Label>
								<Select.Root type="single" name="role" items={roles} value="viewer">
									<Select.Trigger id="invite-role" class="w-full">
										<Select.Value />
									</Select.Trigger>
									<Select.Content>
										<Select.Item value="viewer">{t('role_viewer')}</Select.Item>
										<Select.Item value="admin">{t('role_admin')}</Select.Item>
									</Select.Content>
								</Select.Root>
							</div>
							<div class="grid gap-1.5">
								<Label for="invite-expiry">{t('invite_expiry')}</Label>
								<Select.Root type="single" name="expires_in_sec" items={expiries} value="604800">
									<Select.Trigger id="invite-expiry" class="w-full">
										<Select.Value />
									</Select.Trigger>
									<Select.Content>
										{#each expiries as item (item.value)}
											<Select.Item value={item.value}>{item.label}</Select.Item>
										{/each}
									</Select.Content>
								</Select.Root>
							</div>
							<div class="grid gap-1.5">
								<Label for="invite-uses">{t('invite_uses')}</Label>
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
								<Button type="submit">{t('invite_create')}</Button>
								<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('common_cancel')}</Dialog.Close>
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
		label={t('invite_pending')}
		empty={t('invite_none')}
		rowKey={(invite) => invite.id}
		pageSize={25}
		bind:page={() => inviteTable.page, (next) => (inviteTable.page = next)}
	>
		{#snippet cell(invite, column)}
			{#if column.key === 'role'}
				{roleName(invite.role)}
			{:else if column.key === 'created_by'}
				{invite.created_by}
			{:else if column.key === 'expires'}
				<LocalTime iso={invite.expires_at} />
			{:else if column.key === 'uses'}
				{invite.uses}/{invite.max_uses}
			{:else if column.key === 'status'}
				{t(`invite_${inviteStatus(invite)}`)}
			{:else if !invite.revoked_at}
				<ConfirmAction
					id="revoke-invite-{invite.id}"
					action={actionUrlFrom(page.url, 'revokeInvite')}
					label={t('invite_revoke')}
					confirmLabel={t('invite_revoke')}
					icon={Ban}
					destructive
					message={t('invite_revoke_confirm')}
					hidden={[{ name: 'invite_id', value: invite.id }]}
					rowLabel={t('invite_revoke_row', { id: invite.id })}
				/>
			{/if}
		{/snippet}
	</DataTable>
{/if}

{#if canOwner}
	<Card.Root class="mt-4">
		<Card.Header>
			<Card.Title>{t('member_transfer')}</Card.Title>
		</Card.Header>
		<Card.Content>
			<div class="grid gap-3">
				{#if successors.length === 0}
					<p class="text-muted-foreground text-sm">{t('member_transfer_first')}</p>
				{:else}
					<div class="grid gap-1.5">
						<Label for="new-owner">{t('member_new_owner')}</Label>
						<Select.Root type="single" bind:value={ownerId} required>
							<Select.Trigger id="new-owner" class="w-full">
								<Select.Value>{newOwner ? t('member_name_email', { name: newOwner.name, email: newOwner.email }) : t('member_pick')}</Select.Value>
							</Select.Trigger>
							<Select.Content>
								{#each successors as member (member.user_id)}
									<Select.Item value={member.user_id}>{t('member_name_email', { name: member.name, email: member.email })}</Select.Item>
								{/each}
							</Select.Content>
						</Select.Root>
					</div>
					<div>
						<ConfirmAction
							id="transfer-project"
							action={actionUrlFrom(page.url, 'transfer')}
							label={t('member_transfer')}
							confirmLabel={t('member_transfer')}
							icon={UserCog}
							destructive={false}
							message={t('omember_transfer_confirm', { name: newOwner?.name || newOwner?.email || '' })}
							hidden={[{ name: 'user_id', value: ownerId }]}
							disabled={!newOwner}
							closeOnFailure
							failureFocusId="members-error"
							passkeyNeeds={t('member_transfer_passkey')}
						/>
					</div>
				{/if}
			</div>
		</Card.Content>
	</Card.Root>
{/if}
