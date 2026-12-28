<script lang="ts">
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { createDraftFollower } from '$lib/draft-field';
	import { untrack } from 'svelte';
	import { ORG_ERROR_ID } from '$lib/org-view';
	import { enhance } from '$lib/forms';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { t, textParts } from '$lib/i18n';
	import ConfirmAction from '$lib/components/ConfirmAction.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { HandleField } from '@more-than-code/product-kit-web/handle-field';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { AccountToOrg } from '@more-than-code/product-kit-web/project-people';
	import type { Org } from '$lib/api-types';
	import { convertAccount } from '$lib/project-people';
	import type { HandleRefusal } from '$lib/org-handle';
	import { actionUrlFrom } from '$lib/url';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';

	let {
		org,
		canOwner,
		message,
		handleError = null
	}: { org: Org; canOwner: boolean; message: string | null; handleError?: HandleRefusal | null } = $props();

	// The rename field keeps what was typed across Refresh; it follows the name only when the name changes.
	let renameDraft = $state(untrack(() => org.name));
	const followName = createDraftFollower(untrack(() => org.name));
	$effect(() => {
		const next = followName(org.name, untrack(() => renameDraft));
		if (next !== untrack(() => renameDraft)) renameDraft = next;
	});
	let handleDraft = $state(untrack(() => org.handle ?? ''));
	const followHandle = createDraftFollower(untrack(() => org.handle ?? ''));
	$effect(() => {
		const next = followHandle(org.handle ?? '', untrack(() => handleDraft));
		if (next !== untrack(() => handleDraft)) handleDraft = next;
	});
</script>

{#if message}
	<div id={ORG_ERROR_ID} tabindex="-1" class="mb-4 max-w-full min-w-0 break-words rounded-md focus-visible:ring-3 focus-visible:ring-ring">
		<Notice tone="error"><MessageText text={message} /></Notice>
	</div>
{/if}
{#if org.personal}
	<!-- api-v1 v1.126: nobody else can be in the account, so sharing starts by making it an organization. -->
	<Card.Root class="mb-4">
		<Card.Header>
			<Card.Title>{t('account_share')}</Card.Title>
			<Card.Description>{t('account_share_about')}</Card.Description>
		</Card.Header>
		<Card.Content>
			<AccountToOrg
				name={org.handle}
				note={t('people_server_note')}
				onconvert={async (handle) => {
					await convertAccount(org.id, handle);
					// Its Members tab is where the first person is added.
					await goto(`/orgs/${org.id}?tab=members`, { invalidateAll: true });
				}}
			/>
		</Card.Content>
	</Card.Root>
{:else}
<Card.Root class="mb-4">
	<Card.Header>
		<Card.Title>{t('psettings_rename')}</Card.Title>
	</Card.Header>
	<Card.Content>
		<form method="POST" action={actionUrlFrom(page.url, 'rename')} class="grid gap-3" use:enhance>
			<Label class="grid gap-1.5" for="org-rename">
				{t('oset_name')}
				<Input id="org-rename" name="name" bind:value={renameDraft} required maxlength={80} autocomplete="off" />
			</Label>
			<div>
				<Button type="submit">{t('oset_rename')}</Button>
			</div>
		</form>
	</Card.Content>
</Card.Root>
<!-- api-v1 v1.85: the unique name. Only the owner sets it. -->
<Card.Root class="mb-4">
	<Card.Header>
		<Card.Title>{t('oset_handle')}</Card.Title>
		<Card.Description>{t(org.handle ? 'oset_handle_about' : 'oset_handle_none')}</Card.Description>
	</Card.Header>
	<Card.Content>
		{#if canOwner}
			<form method="POST" action={actionUrlFrom(page.url, 'setHandle')} class="grid gap-3" use:enhance>
				<HandleField name="handle" label={t('oset_handle')} bind:value={handleDraft} current={org.handle} error={handleError} />
				<div>
					<Button type="submit">{t('common_save')}</Button>
				</div>
			</form>
		{:else}
			{#if org.handle}<p class="font-mono text-sm break-all">{org.handle}</p>{/if}
			<p class="text-muted-foreground text-sm">{t('oset_handle_owner_only')}</p>
		{/if}
	</Card.Content>
</Card.Root>
{/if}
<!-- api-v1 v1.58: the metrics_retention problem links here (#metrics-retention). -->
<Card.Root id="metrics-retention" class="mb-4 scroll-mt-4">
	<Card.Header>
		<Card.Title>{t('oset_retention')}</Card.Title>
		<Card.Description>
			{t(org.personal ? 'oset_retention_about_account' : 'oset_retention_about')}
		</Card.Description>
	</Card.Header>
	<Card.Content class="text-sm">
		<p>
			{#each textParts('oset_retention_fix') as part, index (index)}{#if part.name}<code class="bg-muted rounded px-1 py-0.5 font-mono break-all">{part.name === 'jobs' ? 'timescaledb_information.job_stats' : 'timescaledb.max_background_workers'}</code>{:else}{part.text}{/if}{/each}
		</p>
	</Card.Content>
</Card.Root>
{#if org.personal}
	<p class="text-muted-foreground text-sm">{t('account_no_delete')}</p>
{:else if canOwner}
	<Card.Root>
		<Card.Header>
			<Card.Title>{t('catalog_delete')}</Card.Title>
			<Card.Description>{t('oset_delete_about')}</Card.Description>
		</Card.Header>
		<Card.Content>
			<ConfirmAction
				closeOnFailure
				failureFocusId={ORG_ERROR_ID}
				id="delete-org"
				action={actionUrlFrom(page.url, 'deleteOrg')}
				label={t('oset_delete')}
				confirmLabel={t('oset_delete')}
				icon={Trash2}
				destructive
				message={t('oset_delete_confirm', { name: org.name })}
				typeToConfirm={{ name: 'confirm', expected: org.name, label: t('psettings_type_name', { name: org.name }) }}
				passkeyNeeds={t('oset_delete_passkey')}
				passkeyIfSet
			/>
		</Card.Content>
	</Card.Root>
{:else}
	<p class="text-muted-foreground text-sm">{t('oset_owner_only')}</p>
{/if}
