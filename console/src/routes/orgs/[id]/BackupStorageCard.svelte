<script lang="ts">
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { page } from '$app/state';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { FormDialog } from '@more-than-code/product-kit-web/form-dialog';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyRemoveForm from '$lib/components/PasskeyRemoveForm.svelte';
	import type { BackupStorage } from '$lib/database-shape';
	import { t } from '$lib/i18n';
	import { toastStorageSaved } from '$lib/success-toast';
	import { actionUrlFrom } from '$lib/url';
	import BackupStorageForm from './BackupStorageForm.svelte';

	/** Org Settings → Backup storage (api-v1 v1.91): the bucket every project's database backups go to. */
	let {
		storage,
		message = null,
		saveMessage = null,
		removeMessage = null,
		stepUp = false,
		orgId,
		orgName,
		personal = false
	}: {
		storage: BackupStorage | null;
		/** The storage could not be read. */
		message?: string | null;
		saveMessage?: string | null;
		removeMessage?: string | null;
		/** The API asked for the passkey check on the last save or removal. */
		stepUp?: boolean;
		orgId: string;
		orgName: string;
		/** The person's own account (api-v1 v1.126). */
		personal?: boolean;
	} = $props();

	let saved = false;
	function closed() {
		if (saved) toastStorageSaved();
		saved = false;
	}
</script>

<!-- The backup_storage problem and the Databases tab link here (#backup-storage). -->
<Card.Root id="backup-storage" class="mb-4 scroll-mt-4">
	<Card.Header class="max-sm:has-data-[slot=card-action]:grid-cols-1">
		<Card.Title>{t('bstore_title')}</Card.Title>
		<Card.Description>{t(personal ? 'bstore_about_account' : 'bstore_about')}</Card.Description>
		{#if message == null}
			<Card.Action class="flex flex-wrap gap-2 max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-3 max-sm:justify-self-start">
				<FormDialog
					id="change-backup-storage"
					label={storage ? t('bstore_change') : t('bstore_set')}
					icon={null}
					title={storage ? t('bstore_change') : t('bstore_set')}
					description={t('bstore_form_about')}
					failed={saveMessage != null}
					holdOutside
					onCloseComplete={closed}
				>
					{#snippet children(settle, cancel)}
						<BackupStorageForm
							{storage}
							{orgId}
							action={actionUrlFrom(page.url, 'saveBackupStorage')}
							message={saveMessage}
							stepUp={stepUp && saveMessage != null}
							onSettled={(result) => {
								saved = result === 'redirect';
								settle(result);
							}}
							{cancel}
						/>
					{/snippet}
				</FormDialog>
				{#if storage}
					<FormDialog
						id="remove-backup-storage"
						label={t('bstore_remove')}
						icon={Trash2}
						title={t('bstore_remove')}
						description={t('bstore_remove_about', { organization: orgName })}
						failed={removeMessage != null}
					>
						{#snippet children(settle, cancel)}
							<PasskeyRemoveForm action={actionUrlFrom(page.url, 'removeBackupStorage')} label={t('bstore_remove')} needs={t('bstore_needs_passkey')} message={removeMessage} stepUp={stepUp && removeMessage != null} onSettled={settle} {cancel} />
						{/snippet}
					</FormDialog>
				{/if}
			</Card.Action>
		{/if}
	</Card.Header>
	<Card.Content class="text-sm">
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{:else if storage}
			<dl class="grid gap-x-4 gap-y-0.5 max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
				{#each [[t('bstore_endpoint'), storage.endpoint], [t('bstore_region'), storage.region], [t('bstore_bucket'), storage.bucket], [t('bstore_key_id'), storage.key_id], [t('bstore_recovery_public'), storage.recovery_key]] as [label, value] (label)}
					<dt class="text-muted-foreground">{label}</dt>
					<dd class="font-mono break-all" translate="no">{value}</dd>
				{/each}
			</dl>
		{:else}
			<p class="text-muted-foreground">{t('bstore_none')}</p>
		{/if}
	</Card.Content>
</Card.Root>
