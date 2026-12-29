<script lang="ts">
	import Ban from '@lucide/svelte/icons/ban';
	import { enhance } from '$lib/forms';
	import { goto, invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { t } from '$lib/i18n';
	import { roleName } from '$lib/roles';
	import MessageText from '$lib/components/MessageText.svelte';
	import { tick, untrack } from 'svelte';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { ProjectPeople, ProjectVisibility, type ProjectPerson } from '@more-than-code/product-kit-web/project-people';
	import type { RowMenuItem } from '@more-than-code/product-kit-web/row-menu';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { Invite, InviteRole, Member, OrgMember, Project } from '$lib/api-types';
	import { orgInWords, projectOrgName } from '$lib/org-name';
	import { addMember, candidatePeople, convertAccount, convertNote, inviteMember, projectPeople, refusalText, removeMember, setMemberRole, setVisibility, type Candidate } from '$lib/project-people';
	import { formDialogOutcome, nextFormDialog, nextInviteSecret, type DialogOutcome } from '$lib/dialog-open';
	import { tableUrl } from '$lib/table-url';
	import { actionUrlFrom } from '$lib/url';
	import Link from '@lucide/svelte/icons/link';
	import UserCog from '@lucide/svelte/icons/user-cog';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import * as Select from '@more-than-code/product-kit-web/select';

	/**
	 * Who can open the project (docs/spec-personal-spaces.md, "Console"): the kit's visibility control and people panel, then
	 * the invite links. The panel's changes call the API here, because it words a refusal in its own dialog.
	 */
	let {
		project,
		members,
		orgMembers = [],
		orgMembersMessage = null,
		candidates = [],
		candidatesMessage = null,
		hasHost = false,
		omitted,
		truncated,
		canAdmin,
		canOwner,
		canOrgAdmin,
		currentUserId,
		message,
		unread = false,
		invites = [],
		invitesOmitted = 0,
		invitesTruncated = false,
		invitesMessage = null,
		inviteUrl = null,
		inviteRole = null,
		inviteMessage = null
	}: {
		project: Project;
		members: Member[];
		/** The organization's people: its owners and admins can open every project. */
		orgMembers?: OrgMember[];
		orgMembersMessage?: string | null;
		/** Who in the organization has no role here yet. */
		candidates?: Candidate[];
		candidatesMessage?: string | null;
		/** The project is on a server, whose page every member of the project can open. */
		hasHost?: boolean;
		omitted: number;
		truncated: boolean;
		canAdmin: boolean;
		canOwner: boolean;
		/** Owner or admin of the project's organization: brings in someone new, by email or by link. */
		canOrgAdmin: boolean;
		currentUserId: string | null;
		message: string | null;
		/** The member list could not be read: `message` says why, and no panel shows a wrong list. */
		unread?: boolean;
		invites?: Invite[];
		invitesOmitted?: number;
		invitesTruncated?: boolean;
		invitesMessage?: string | null;
		inviteUrl?: string | null;
		inviteRole?: InviteRole | null;
		inviteMessage?: string | null;
	} = $props();

	const org = $derived(page.data.orgs?.find((item: { id: string }) => item.id === project.org_id) ?? null);
	const personal = $derived(org?.personal === true);
	const organization = $derived(projectOrgName(project, page.data.orgs ?? [], orgInWords) ?? t('common_organization'));
	const people = $derived(projectPeople(members, orgMembers, currentUserId, t('people_owner')));
	/** Someone from outside the organization keeps their role's rights, but manages nobody. */
	const manages = $derived(canAdmin && !members.some((member) => member.user_id === currentUserId && member.outside));

	const account = $derived(
		personal && manages && org
			? {
					name: org.handle ?? null,
					onconvert: async (handle: string) => {
						await convertAccount(org.id, handle);
						await invalidateAll();
					},
					note: convertNote(org.handle)
				}
			: null
	);

	/** What every project member could always do on its server; until v1.126 nothing said so. */
	const withServer = (note: string) => (hasHost ? t('people_with_server', { note }) : note);

	/** A refusal the kit's dialog can't word: the dialog closes and the page says it. */
	let refusal = $state<string | null>(null);

	async function changed(call: Promise<unknown>, invited = false) {
		refusal = null;
		try {
			await call;
		} catch (err) {
			refusal = refusalText(err, invited);
			if (refusal == null) throw err;
		}
		await invalidateAll();
	}

	async function remove(person: ProjectPerson) {
		const call = removeMember(project.id, String(person.id));
		if (!person.you) return changed(call);
		await call;
		// Someone who left may not be able to open this page any more.
		await goto('/projects', { invalidateAll: true });
	}

	// Handing over the project: its owner picks "Transfer ownership" on a person with a role here.
	let newOwner = $state.raw<ProjectPerson | null>(null);
	let transferRequest = $state(0);

	async function transferTo(person: ProjectPerson) {
		newOwner = person;
		await tick();
		transferRequest += 1;
	}

	function actions(person: ProjectPerson): RowMenuItem[] {
		if (!canOwner || person.you || person.fixedRole || person.source === 'outside' || !person.own) return [];
		return [{ key: 'transfer', label: t('member_transfer'), icon: UserCog, onselect: () => void transferTo(person) }];
	}
	/** Who made a link: a member of the project, or an owner or admin of its organization. */
	const makerName = (id: string) => {
		const maker = [...members, ...orgMembers].find((row) => row.user_id === id);
		return maker?.name || maker?.email || t('common_na');
	};
	const personName = (person: ProjectPerson) => person.name || person.email || '';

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
{#if refusal}
	<div class="mb-4 max-w-full min-w-0 break-words"><Notice tone="error"><MessageText text={refusal} /></Notice></div>
{/if}
<div class="grid min-w-0 gap-6">
	<ProjectVisibility
		value={project.visibility ?? 'private'}
		values={['private', 'org_view']}
		project={project.name}
		org={organization}
		{manages}
		account={personal}
		notes={{ org_view: t('people_view_note') }}
		onchange={(value) => changed(setVisibility(project.id, value === 'org_view' ? 'org_view' : 'private'))}
	/>
	{#if !unread}
		<ProjectPeople
			title={t('perm_members')}
			project={project.name}
			org={organization}
			{people}
			visibility={project.visibility ?? 'private'}
			{manages}
			roles={['admin', 'viewer']}
			roleNotes={{ admin: withServer(t('people_admin_note')), viewer: withServer(t('people_viewer_note')) }}
			candidates={candidatePeople(candidates)}
			{account}
			{actions}
			onadd={(person, role) => changed(addMember(project.id, String(person.id), role))}
			oninvite={canOrgAdmin ? (email, role) => changed(inviteMember(project.id, email, role), true) : undefined}
			onrole={(person, role) => changed(setMemberRole(project.id, String(person.id), role))}
			onremove={remove}
		/>
	{/if}
	{#if manages && !unread && (candidatesMessage || orgMembersMessage)}
		<Notice tone="info"><MessageText text={candidatesMessage ?? orgMembersMessage ?? ''} /></Notice>
	{/if}
</div>

{#if manages && !personal}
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
			{#if canOrgAdmin}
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
									{t('invite_once', { role: roleName(inviteRole), org: organization })}
								</Dialog.Description>
							{:else}
								<Dialog.Description>{t('invite_about', { org: organization })}</Dialog.Description>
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
			{/if}
		{/snippet}
	</PageHeader>
	{#if !canOrgAdmin}<p class="text-muted-foreground mb-2 text-sm">{t('invite_ask', { org: organization })}</p>{/if}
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
				{makerName(invite.created_by)}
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

{#if newOwner}
	<ConfirmAction
		id="transfer-project"
		action={actionUrlFrom(page.url, 'transfer')}
		label={t('member_transfer')}
		confirmLabel={t('member_transfer')}
		icon={UserCog}
		destructive={false}
		message={t('omember_transfer_confirm', { name: personName(newOwner) })}
		hidden={[{ name: 'user_id', value: String(newOwner.id) }]}
		openRequest={transferRequest}
		showTrigger={false}
		closeOnFailure
		failureFocusId="members-error"
		passkeyNeeds={t('member_transfer_passkey')}
	/>
{/if}
