<script lang="ts">
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import Ban from '@lucide/svelte/icons/ban';
	import { ORG_ERROR_ID } from '$lib/org-view';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import { t } from '$lib/i18n';
	import UserCog from '@lucide/svelte/icons/user-cog';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { FormDialog } from '@more-than-code/product-kit-web/form-dialog';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import type { OrgMember } from '$lib/api-types';
	import LeavingProjects from './LeavingProjects.svelte';
	import { roleName } from '$lib/roles';
	import { toastMemberAdded } from '$lib/success-toast';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Avatar } from '@more-than-code/product-kit-web/account-menu';
	import { DataTable, searchRows, type Column } from '@more-than-code/product-kit-web/data-table';
	import { FilterBar } from '@more-than-code/product-kit-web/filter-bar';
	import * as Card from '@more-than-code/product-kit-web/card';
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
		orgId,
		orgName,
		message,
		addMemberMessage = null
	}: {
		members: OrgMember[];
		omitted: number;
		truncated: boolean;
		canAdmin: boolean;
		canOwner: boolean;
		currentUserId: string | null;
		orgId: string;
		orgName: string;
		message: string | null;
		addMemberMessage?: string | null;
	} = $props();

	/** What tells a person apart in a sentence: the email where it may be seen (api-v1 v1.126), else the name. */
	const who = (member: OrgMember) => member.email ?? member.name;
	const ownerOf = $derived(members.find((member) => member.role === 'owner'));

	const columns = $derived<Column<OrgMember>[]>([
		{ key: 'name', label: t('common_name'), sortable: true, value: (member) => member.name, class: 'whitespace-normal break-words' },
		// Only the organization's owner and admins see the others' emails.
		...(canAdmin ? [{ key: 'email', label: t('member_email'), sortable: true, value: (member: OrgMember) => member.email, class: 'whitespace-normal break-words' }] : []),
		// Blank where the Actions column's role select already shows it: a stacked phone row leaves the field out.
		{
			key: 'role',
			label: t('member_role'),
			sortable: true,
			searchable: false,
			value: (member) => (canAdmin && member.role !== 'owner' ? '' : roleName(member.role)),
			compare: (a, b) => a.role.localeCompare(b.role)
		},
		{ key: 'added', label: t('omember_added'), sortable: true, searchable: false, value: (member) => member.added_at },
		// Blank for the owner, who has no controls: a stacked phone row leaves the field out.
		{ key: 'actions', label: t('common_actions'), srLabel: true, searchable: false, class: 'whitespace-normal', value: (member) => (member.role === 'owner' ? '' : roleName(member.role)) }
	]);
	// The closed selects show these labels; the forms post the values.
	const roles = $derived([
		{ value: 'member', label: t('role_member') },
		{ value: 'admin', label: t('role_admin') }
	]);
	const table = tableUrl('members');
	const shown = $derived(searchRows(members, columns, table.values.q));

	let addedEmail = '';
	const successors = $derived(members.filter((member) => member.role !== 'owner'));
	let ownerId = $state('');
	const ownerLabel = $derived(successors.find((member) => member.user_id === ownerId)?.email ?? '');
	const ownerName = $derived(successors.find((member) => member.user_id === ownerId)?.name || ownerLabel);
</script>

{#if message}
	<div id={ORG_ERROR_ID} tabindex="-1" class="mb-4 max-w-full min-w-0 break-words rounded-md focus-visible:ring-3 focus-visible:ring-ring">
		<Notice tone="error"><MessageText text={message} /></Notice>
	</div>
{/if}
<p class="text-muted-foreground mb-4 text-sm">
	{t('omember_about')}
</p>
{#if omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_rows_omitted', { count: omitted })}</p>
{/if}
{#if truncated}
	<p class="text-muted-foreground mb-2 text-sm">{t('common_more_items')}</p>
{/if}
<PageHeader level={2} title={t('perm_members')} headingId="org-members-heading">
	{#snippet actions()}
		{#if canAdmin}
			<FormDialog id="add-org-member" label={t('member_add')} title={t('member_add')} description={t('omember_add_about')} failed={addMemberMessage != null} onCloseComplete={() => addedEmail && toastMemberAdded(addedEmail)}>
				{#snippet children(settle, cancel)}
					<form
						method="POST"
						action={actionUrlFrom(page.url, 'addMember')}
						class="grid gap-3"
						use:enhance={({ formData }) => {
							const email = String(formData.get('email') ?? '').trim();
							return async ({ result, update }) => {
								await update();
								addedEmail = result.type === 'redirect' ? email : '';
								settle(result.type);
							};
						}}
					>
						{#if addMemberMessage}
							<Notice tone="error"><MessageText text={addMemberMessage} /></Notice>
						{/if}
						<Label class="grid gap-1.5" for="org-member-email">
							{t('member_email')}
							<Input id="org-member-email" name="email" type="email" required maxlength={254} autocomplete="off" />
						</Label>
						<div class="grid gap-1.5">
							<Label for="org-member-new-role">{t('member_role')}</Label>
							<Select.Root type="single" name="role" items={roles} value="member">
								<Select.Trigger id="org-member-new-role" class="w-full sm:w-40">
									<Select.Value />
								</Select.Trigger>
								<Select.Content>
									<Select.Item value="member">{t('role_member')}</Select.Item>
									<Select.Item value="admin">{t('role_admin')}</Select.Item>
								</Select.Content>
							</Select.Root>
						</div>
						<div class="flex flex-wrap items-center gap-2">
							<Button type="submit">{t('member_add')}</Button>
							{@render cancel()}
						</div>
					</form>
				{/snippet}
			</FormDialog>
		{/if}
	{/snippet}
</PageHeader>
<FilterBar
	bind:query={() => table.values.q, (next) => (table.values.q = next)}
	searchLabel={t('omember_search')}
	count={shown.length}
	total={members.length}
	active={table.values.q !== ''}
	onclear={() => table.reset(['q'])}
/>
<DataTable
	rows={shown}
	{columns}
	label={t('perm_members')}
	empty={t('member_none')}
	emptyFiltered={t('omember_no_match')}
	total={members.length}
	rowKey={(member) => member.user_id}
	pageSize={25}
	resetOn={[table.values.q]}
	bind:sort={() => table.sort, (next) => (table.sort = next)}
	bind:page={() => table.page, (next) => (table.page = next)}
>
	{#snippet cell(member, column)}
		{@const self = member.user_id === currentUserId}
		{#if column.key === 'name'}
			<span class="flex min-w-0 items-center gap-2">
				<Avatar name={member.name} src={member.avatar_url} />
				<span class="min-w-0">
					{member.name}
					{#if self}
						<span class="text-muted-foreground text-sm">{t('member_you')}</span>
					{/if}
				</span>
			</span>
		{:else if column.key === 'email'}
			{member.email}
		{:else if column.key === 'role'}
			{roleName(member.role)}
		{:else if column.key === 'added'}
			<LocalTime iso={member.added_at} />
		{:else}
			{#if member.role !== 'owner'}
				<div class="flex flex-wrap items-end gap-2">
					{#if canAdmin}
						<form method="POST" action={actionUrlFrom(page.url, 'changeRole')} class="flex flex-wrap items-end gap-2" use:enhance>
							<Input type="hidden" name="user_id" value={member.user_id} />
							<Label class="sr-only" for="org-member-role-{member.user_id}">{t('member_role_for', { email: who(member) })}</Label>
							<Select.Root type="single" name="role" items={roles} value={member.role === 'admin' ? 'admin' : 'member'}>
								<Select.Trigger id="org-member-role-{member.user_id}" class="w-28">
									<Select.Value />
								</Select.Trigger>
								<Select.Content>
									<Select.Item value="admin">{t('role_admin')}</Select.Item>
									<Select.Item value="member">{t('role_member')}</Select.Item>
								</Select.Content>
							</Select.Root>
							<RowAction type="submit" label={t('member_change_role', { email: who(member) })} icon={UserCog} />
						</form>
					{/if}
					{#if canAdmin || self}
						<ConfirmAction
							closeOnFailure
							failureFocusId={ORG_ERROR_ID}
							id="remove-org-member-{member.user_id}"
							action={actionUrlFrom(page.url, 'removeMember')}
							label={t('common_remove')}
							confirmLabel={self ? t('omember_leave') : t('common_remove')}
							icon={self ? Ban : UserMinus}
							destructive
							message={self ? t('omember_leave_confirm') : t('omember_remove_confirm', { email: who(member) })}
							hidden={[{ name: 'user_id', value: member.user_id }]}
							rowLabel={self ? t('omember_leave') : t('member_remove_row', { email: who(member) })}
						>
							{#snippet details()}<LeavingProjects {orgId} userId={member.user_id} {self} owner={ownerOf?.name || ownerOf?.email || orgName} />{/snippet}
						</ConfirmAction>
					{/if}
				</div>
			{/if}
		{/if}
	{/snippet}
</DataTable>

{#if canOwner}
	<Card.Root class="mt-4">
		<Card.Header>
			<Card.Title>{t('member_transfer')}</Card.Title>
			<Card.Description>{t('omember_transfer_about')}</Card.Description>
		</Card.Header>
		<Card.Content>
			<div class="grid gap-3">
				{#if successors.length === 0}
					<p class="text-muted-foreground text-sm">{t('member_transfer_first')}</p>
				{:else}
					<div class="grid gap-1.5">
						<Label for="org-new-owner">{t('member_new_owner')}</Label>
						<Select.Root type="single" bind:value={ownerId} required>
							<Select.Trigger id="org-new-owner" class="w-full">
								<Select.Value>{ownerLabel || t('member_pick')}</Select.Value>
							</Select.Trigger>
							<Select.Content>
								{#each successors as member (member.user_id)}
									<Select.Item value={member.user_id}>{member.email ? t('member_name_email', { name: member.name, email: member.email }) : member.name}</Select.Item>
								{/each}
							</Select.Content>
						</Select.Root>
					</div>
					<div>
						<ConfirmAction
							id="transfer-org"
							action={actionUrlFrom(page.url, 'transfer')}
							label={t('member_transfer')}
							confirmLabel={t('member_transfer')}
							icon={UserCog}
							destructive={false}
							message={t('omember_transfer_confirm', { name: ownerName })}
							hidden={[{ name: 'user_id', value: ownerId }]}
							disabled={ownerId === ''}
							closeOnFailure
							failureFocusId={ORG_ERROR_ID}
							passkeyNeeds={t('member_transfer_passkey')}
						/>
					</div>
				{/if}
			</div>
		</Card.Content>
	</Card.Root>
{/if}
