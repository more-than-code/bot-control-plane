<script lang="ts">
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import Ban from '@lucide/svelte/icons/ban';
	import { ORG_ERROR_ID } from '$lib/org-view';
	import { enhance } from '$lib/forms';
	import { page } from '$app/state';
	import UserCog from '@lucide/svelte/icons/user-cog';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { FormDialog } from '@more-than-code/product-kit-web/form-dialog';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { RowAction } from '@more-than-code/product-kit-web/row-action';
	import type { OrgMember } from '$lib/api-types';
	import { toastMemberAdded } from '$lib/success-toast';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import { Button } from '@more-than-code/product-kit-web/button';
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
		message,
		addMemberMessage = null
	}: {
		members: OrgMember[];
		omitted: number;
		truncated: boolean;
		canAdmin: boolean;
		canOwner: boolean;
		currentUserId: string | null;
		message: string | null;
		addMemberMessage?: string | null;
	} = $props();

	const columns = $derived<Column<OrgMember>[]>([
		{ key: 'name', label: 'Name', sortable: true, value: (member) => member.name, class: 'whitespace-normal break-words' },
		{ key: 'email', label: 'Email', sortable: true, value: (member) => member.email, class: 'whitespace-normal break-words' },
		// Blank where the Actions column's role select already shows it: a stacked phone row leaves the field out.
		{
			key: 'role',
			label: 'Role',
			sortable: true,
			searchable: false,
			value: (member) => (canAdmin && member.role !== 'owner' ? '' : member.role),
			compare: (a, b) => a.role.localeCompare(b.role)
		},
		{ key: 'added', label: 'Added', sortable: true, searchable: false, value: (member) => member.added_at },
		// Blank for the owner, who has no controls: a stacked phone row leaves the field out.
		{ key: 'actions', label: 'Actions', srLabel: true, searchable: false, class: 'whitespace-normal', value: (member) => (member.role === 'owner' ? '' : member.role) }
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
		<Notice tone="error">{message}</Notice>
	</div>
{/if}
<p class="text-muted-foreground mb-4 text-sm">
	Owners and admins manage the organization's hosts, approve new hosts and set host access, and act as admin on every project in it.
	Members see only the projects they belong to.
</p>
{#if omitted > 0}
	<p class="text-muted-foreground mb-2 text-sm">{omitted} more {omitted === 1 ? 'row' : 'rows'} left out.</p>
{/if}
{#if truncated}
	<p class="text-muted-foreground mb-2 text-sm">More items not shown</p>
{/if}
<PageHeader level={2} title="Members" headingId="org-members-heading">
	{#snippet actions()}
		{#if canAdmin}
			<FormDialog id="add-org-member" label="Add member" title="Add member" description="The person must have signed in to Deploybot before." failed={addMemberMessage != null} onCloseComplete={() => addedEmail && toastMemberAdded(addedEmail)}>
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
							<Notice tone="error">{addMemberMessage}</Notice>
						{/if}
						<Label class="grid gap-1.5" for="org-member-email">
							Email
							<Input id="org-member-email" name="email" type="email" required maxlength={254} autocomplete="off" />
						</Label>
						<div class="grid gap-1.5">
							<Label for="org-member-new-role">Role</Label>
							<Select.Root type="single" name="role" value="member">
								<Select.Trigger id="org-member-new-role" class="w-full sm:w-40">
									<Select.Value />
								</Select.Trigger>
								<Select.Content>
									<Select.Item value="member">member</Select.Item>
									<Select.Item value="admin">admin</Select.Item>
								</Select.Content>
							</Select.Root>
						</div>
						<div class="flex flex-wrap items-center gap-2">
							<Button type="submit">Add member</Button>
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
	searchLabel="Search name or email"
	count={shown.length}
	total={members.length}
	active={table.values.q !== ''}
	onclear={() => table.reset(['q'])}
/>
<DataTable
	rows={shown}
	{columns}
	label="Members"
	empty="No members returned."
	emptyFiltered="No members match this search."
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
			{member.name}
			{#if self}
				<span class="text-muted-foreground text-sm">(you)</span>
			{/if}
		{:else if column.key === 'email'}
			{member.email}
		{:else if column.key === 'role'}
			{member.role}
		{:else if column.key === 'added'}
			<LocalTime iso={member.added_at} />
		{:else}
			{#if member.role !== 'owner'}
				<div class="flex flex-wrap items-end gap-2">
					{#if canAdmin}
						<form method="POST" action={actionUrlFrom(page.url, 'changeRole')} class="flex flex-wrap items-end gap-2" use:enhance>
							<Input type="hidden" name="user_id" value={member.user_id} />
							<Label class="sr-only" for="org-member-role-{member.user_id}">Role for {member.email}</Label>
							<Select.Root type="single" name="role" value={member.role === 'admin' ? 'admin' : 'member'}>
								<Select.Trigger id="org-member-role-{member.user_id}" class="w-28">
									<Select.Value />
								</Select.Trigger>
								<Select.Content>
									<Select.Item value="admin">admin</Select.Item>
									<Select.Item value="member">member</Select.Item>
								</Select.Content>
							</Select.Root>
							<RowAction type="submit" label="Change role {member.email}" icon={UserCog} />
						</form>
					{/if}
					{#if canAdmin || self}
						<ConfirmAction
							closeOnFailure
							failureFocusId={ORG_ERROR_ID}
							id="remove-org-member-{member.user_id}"
							action={actionUrlFrom(page.url, 'removeMember')}
							label="Remove"
							confirmLabel={self ? 'Leave organization' : 'Remove'}
							icon={self ? Ban : UserMinus}
							destructive
							message={self ? 'Leave this organization? Projects you are a member of keep your project role.' : `Remove ${member.email} from this organization? Their project roles stay.`}
							hidden={[{ name: 'user_id', value: member.user_id }]}
							rowLabel={self ? 'Leave organization' : `Remove ${member.email}`}
						/>
					{/if}
				</div>
			{/if}
		{/if}
	{/snippet}
</DataTable>

{#if canOwner}
	<Card.Root class="mt-4">
		<Card.Header>
			<Card.Title>Transfer ownership</Card.Title>
			<Card.Description>The new owner must already be a member of the organization.</Card.Description>
		</Card.Header>
		<Card.Content>
			<div class="grid gap-3">
				{#if successors.length === 0}
					<p class="text-muted-foreground text-sm">Add another member before transferring ownership.</p>
				{:else}
					<div class="grid gap-1.5">
						<Label for="org-new-owner">New owner</Label>
						<Select.Root type="single" bind:value={ownerId} required>
							<Select.Trigger id="org-new-owner" class="w-full">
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
						<ConfirmAction
							id="transfer-org"
							action={actionUrlFrom(page.url, 'transfer')}
							label="Transfer ownership"
							confirmLabel="Transfer ownership"
							icon={Ban}
							destructive={false}
							message="Make {ownerName} the owner? You become an admin."
							hidden={[{ name: 'user_id', value: ownerId }]}
							disabled={ownerId === ''}
							closeOnFailure
							failureFocusId={ORG_ERROR_ID}
						/>
					</div>
				{/if}
			</div>
		</Card.Content>
	</Card.Root>
{/if}
