<script lang="ts">
	import ArrowRightLeft from '@lucide/svelte/icons/arrow-right-left';
	import DatabaseBackup from '@lucide/svelte/icons/database-backup';
	import FlaskConical from '@lucide/svelte/icons/flask-conical';
	import Pencil from '@lucide/svelte/icons/pencil';
	import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
	import SquareTerminal from '@lucide/svelte/icons/square-terminal';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { page } from '$app/state';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { FormDialog } from '@more-than-code/product-kit-web/form-dialog';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import type { EnvSet, Host } from '$lib/api-types';
	import DatabaseRunState from '$lib/components/DatabaseRunState.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyRemoveForm from '$lib/components/PasskeyRemoveForm.svelte';
	import { comparedText, databaseBusy, keepText, leftOut, networkText, scheduleText, sizeText, testText, type Database, type Noted } from '$lib/database-shape';
	import { enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { orgInWords, projectOrgName } from '$lib/org-name';
	import type { ProjectActionData } from '$lib/project-action';
	import { toastBackupStarted, toastDatabaseSaved, toastTestStarted } from '$lib/success-toast';
	import { actionUrlFrom } from '$lib/url';
	import BuiltInOff from './BuiltInOff.svelte';
	import BuiltInSwitch, { type SwitchProject } from '$lib/components/BuiltInSwitch.svelte';
	import DatabaseForm from './DatabaseForm.svelte';
	import DatabaseHistoryDialog from './DatabaseHistoryDialog.svelte';
	import DatabaseMoveForm from './DatabaseMoveForm.svelte';

	/** The Databases tab (api-v1 v1.93): what Deploybot backs up in this project, and how the last backup, restore test and restore went. */
	let {
		databases,
		omitted = 0,
		message = null,
		failure = null,
		canAdmin,
		canOrgAdmin,
		hosts,
		envSets,
		project
	}: {
		databases: Database[];
		omitted?: number;
		message?: string | null;
		/** The last action's refusal, when it was one of this tab's. */
		failure?: ProjectActionData | null;
		canAdmin: boolean;
		canOrgAdmin: boolean;
		hosts: Host[];
		envSets: EnvSet[];
		project: SwitchProject & { slug: string; org_id: string | null; org_name?: string | null };
	} = $props();

	/** Backups, tests, restores and moves are turned off for the project (api-v1 v1.152). */
	const off = $derived(project.built_in?.database_jobs.on === false ? project.built_in.database_jobs : null);
	const organization = $derived(projectOrgName(project, page.data.orgs ?? [], orgInWords));
	// Every database waits for the same storage, so it is said once.
	const noStorage = $derived(databases.some((database) => database.missing.some((item) => item.code === 'storage')));
	const own = (database: Database) => database.missing.filter((item) => item.code !== 'storage');

	/** Where a missing piece is fixed, for someone who can. */
	function fixLink(item: Noted, database: Database): { href: string; label: string } | null {
		if (!canAdmin) return null;
		if (item.code === 'secret_missing') return { href: `/projects/${project.id}?tab=settings#env-sets`, label: t('db_open_secrets') };
		if (canOrgAdmin && ['project_not_allowed', 'image_not_allowed', 'host_network', 'network_not_allowed'].includes(item.code)) {
			return { href: `/hosts/${database.host_id}?tab=policy`, label: t('db_open_host_policy') };
		}
		return null;
	}

	let saved: string | null = null;
	function settled(result: string, name: string, settle: (result: string) => void) {
		if (result === 'redirect') saved = name;
		settle(result);
	}
	function closed() {
		if (saved != null) toastDatabaseSaved(saved);
		saved = null;
	}

	let starting = $state<string | null>(null);
	const start =
		(name: string, started: ((name: string) => void) | null): SubmitFunction =>
		({ cancel }) => {
			if (starting != null) return cancel();
			starting = name;
			return async ({ result, update }) => {
				await update();
				starting = null;
				if (result.type === 'redirect') started?.(name);
			};
		};
</script>

<section class="mt-4 grid min-w-0 gap-4" aria-labelledby="databases-heading">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="grid max-w-prose min-w-0 gap-1">
			<h2 id="databases-heading" tabindex="-1" class="text-base font-medium outline-none">{t('db_title')}</h2>
			<p class="text-muted-foreground text-sm">{t('db_about')}</p>
		</div>
		{#if canAdmin && message == null}
			<FormDialog id="add-database" label={t('db_add')} variant="default" title={t('db_add')} description={t('db_add_about')} failed={failure?.databaseForm === ''} holdOutside onCloseComplete={closed}>
				{#snippet children(settle, cancel)}
					<DatabaseForm
						{hosts}
						{envSets}
						projectSlug={project.slug}
						action={actionUrlFrom(page.url, 'saveDatabase')}
						message={failure?.databaseForm === '' ? failure.message : null}
						onSettled={(result, name) => settled(result, name, settle)}
						{cancel}
					/>
				{/snippet}
			</FormDialog>
		{/if}
	</div>

	{#if message}
		<Notice tone="error"><MessageText text={message} /></Notice>
	{/if}
	{#if omitted > 0}
		<Notice tone="warning">{t('common_rows_omitted', { count: omitted })}</Notice>
	{/if}
	{#if off}
		<Notice tone="warning">
			<div class="grid justify-items-start gap-2" id="database-jobs-off">
				<div class="grid gap-1">
					<div class="font-medium">{t('db_off_title')}</div>
					<div><BuiltInOff {off} /> {t('db_off_about')}</div>
				</div>
				{#if canAdmin}<BuiltInSwitch builtIn="database-jobs" {project} asButton />{/if}
			</div>
		</Notice>
	{/if}
	{#if noStorage}
		<Notice tone="warning">
			{t('db_no_storage', { organization: organization || t('common_organization') })}
			{#if canOrgAdmin && project.org_id}
				<a class="underline underline-offset-3" href="/orgs/{project.org_id}?tab=settings#backup-storage">{t('db_no_storage_link')}</a>
			{:else}
				{t('db_no_storage_ask')}
			{/if}
		</Notice>
	{/if}

	{#each databases as database (database.name)}
		{@const good = database.last_good}
		{@const cardFailure = failure?.databaseName === database.name ? failure.message : null}
		{@const busy = databaseBusy(database)}
		{@const others = databases.map((item) => item.name).filter((name) => name !== database.name)}
		{@const undo = database.last_restore?.stored ? database.last_restore : null}
		{@const gaps = good ? leftOut(good) : []}
		<Card.Root data-database={database.name}>
			<Card.Header>
				<Card.Title class="font-mono break-all">{database.name}</Card.Title>
			</Card.Header>
			<Card.Content class="grid grid-cols-[minmax(0,1fr)] gap-4 text-sm">
				{#if cardFailure}
					<div id="database-error-{database.name}" tabindex="-1" class="rounded-md focus-visible:ring-3 focus-visible:ring-ring">
						<Notice tone="error"><MessageText text={cardFailure} /></Notice>
					</div>
				{/if}
				{#each own(database) as item (item.code)}
					{@const link = fixLink(item, database)}
					<Notice tone="warning">
						<MessageText text={item.msg} />
						{#if link}<a class="underline underline-offset-3" href={link.href}>{link.label}</a>{/if}
					</Notice>
				{/each}
				<dl class="grid grid-cols-[minmax(0,1fr)] gap-x-4 gap-y-0.5 max-sm:[&>dd:not(:last-child)]:mb-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-2">
					<dt class="text-muted-foreground">{t('db_last_good')}</dt>
					<dd class="min-w-0 break-words">
						{#if good}
							<LocalTime iso={good.finished_at ?? good.created_at} />
							<span class="text-muted-foreground block">{sizeText(good)}</span>
						{:else}
							{t('db_never')}
						{/if}
					</dd>
					{#if database.last_run && database.last_run.id !== good?.id}
						<dt class="text-muted-foreground">{t('db_last_run')}</dt>
						<dd class="grid min-w-0 gap-1">
							<LocalTime iso={database.last_run.created_at} />
							<DatabaseRunState run={database.last_run} />
						</dd>
					{/if}
					{#if database.last_restore}
						<dt class="text-muted-foreground">{t('db_last_restore')}</dt>
						<dd class="grid min-w-0 justify-items-start gap-1">
							<LocalTime iso={database.last_restore.created_at} />
							{#if database.last_restore.source_at}<span class="text-muted-foreground">{t('db_from_backup')} <LocalTime iso={database.last_restore.source_at} /></span>{/if}
							<DatabaseRunState run={database.last_restore} />
							{#if undo?.state === 'succeeded' && canAdmin}
								<form method="POST" action={actionUrlFrom(page.url, 'restoreDatabase')} class="grid justify-items-start gap-1" use:enhance={start(database.name, null)}>
									<Input type="hidden" name="name" value={database.name} />
									<Input type="hidden" name="run" value={undo.id} />
									<Button type="submit" variant="outline" size="sm" disabled={starting != null || busy || off != null} aria-describedby={off ? 'database-jobs-off' : undefined}>{t('db_undo')}</Button>
									<span class="text-muted-foreground">{t('db_undo_about')}</span>
								</form>
							{/if}
						</dd>
					{/if}
					<dt class="text-muted-foreground">{t('db_last_test')}</dt>
					<dd class="grid min-w-0 gap-1">
						{#if database.last_test}
							<LocalTime iso={database.last_test.created_at} />
							<DatabaseRunState run={database.last_test} />
							{#if database.last_test.state === 'succeeded'}<span class="text-muted-foreground">{comparedText(database.last_test)}</span>{/if}
						{:else}
							{t('db_never')}
						{/if}
						<span class="text-muted-foreground">{testText(database.test)}</span>
					</dd>
					<dt class="text-muted-foreground">{t('db_next')}</dt>
					<dd>{#if database.next_run_at}<LocalTime iso={database.next_run_at} />{:else}{t('db_next_none')}{/if}</dd>
					<dt class="text-muted-foreground">{t('db_schedule')}</dt>
					<dd>{scheduleText(database.schedule)}</dd>
					<dt class="text-muted-foreground">{t('db_keep')}</dt>
					<dd>{keepText(database.keep)}</dd>
					<dt class="text-muted-foreground">{t('db_schemas')}</dt>
					<dd class="font-mono break-all">{database.schemas.join(t('common_list_separator'))}</dd>
					<dt class="text-muted-foreground">{t('db_source')}</dt>
					<dd class="min-w-0 break-words">{database.host_name || t('status_unknown')} · {networkText(database)} · <span class="font-mono break-all">{database.url_ref}</span></dd>
					{#if database.read_url_ref}
						<dt class="text-muted-foreground">{t('db_read_url_short')}</dt>
						<dd class="font-mono break-all">{database.read_url_ref}</dd>
					{/if}
					{#if gaps.length > 0}
						<dt class="text-muted-foreground">{t('db_not_covered')}</dt>
						<dd class="grid gap-1 wrap-anywhere">{#each gaps as line (line)}<p>{line}</p>{/each}</dd>
					{/if}
				</dl>
				<div class="flex flex-wrap items-center gap-2">
					{#if canAdmin}
						<Button href="/projects/{project.id}/databases/{database.name}/sql" variant="outline" aria-label={t('sql_open_name', { name: database.name })}>
							<SquareTerminal class="size-4" />
							{t('sql_open')}
						</Button>
						<form method="POST" action={actionUrlFrom(page.url, 'backupDatabase')} use:enhance={start(database.name, toastBackupStarted)}>
							<Input type="hidden" name="name" value={database.name} />
							<Button type="submit" variant="outline" aria-label={t('db_backup_name', { name: database.name })} disabled={starting != null || busy || off != null} aria-describedby={off ? 'database-jobs-off' : undefined}>
								<DatabaseBackup class="size-4" />
								{t('db_backup_now')}
							</Button>
						</form>
					{/if}
					{#if canAdmin && good?.stored}
						<form method="POST" action={actionUrlFrom(page.url, 'testDatabase')} use:enhance={start(database.name, toastTestStarted)}>
							<Input type="hidden" name="name" value={database.name} />
							<Button type="submit" variant="outline" aria-label={t('db_test_name', { name: database.name })} disabled={starting != null || busy || off != null} aria-describedby={off ? 'database-jobs-off' : undefined}>
								<FlaskConical class="size-4" />
								{t('db_test_now')}
							</Button>
						</form>
						<form method="POST" action={actionUrlFrom(page.url, 'restoreDatabase')} use:enhance={start(database.name, null)}>
							<Input type="hidden" name="name" value={database.name} />
							<Button type="submit" variant="outline" aria-label={t('db_restore_name', { name: database.name })} disabled={starting != null || busy || off != null} aria-describedby={off ? 'database-jobs-off' : undefined}>
								<RotateCcw class="size-4" />
								{t('db_restore')}
							</Button>
						</form>
					{/if}
					<DatabaseHistoryDialog name={database.name} action={actionUrlFrom(page.url, 'databaseRuns')} restoreAction={canAdmin && !off ? actionUrlFrom(page.url, 'restoreDatabase') : null} />
					{#if canAdmin}
						<FormDialog
							id="edit-database-{database.name}"
							label={t('db_edit')}
							icon={Pencil}
							title={t('db_edit_title', { name: database.name })}
							description={t('db_edit_about')}
							failed={failure?.databaseForm === database.name}
							holdOutside
							onCloseComplete={closed}
						>
							{#snippet children(settle, cancel)}
								<DatabaseForm
									{database}
									{hosts}
									{envSets}
									projectSlug={project.slug}
									action={actionUrlFrom(page.url, 'saveDatabase')}
									message={failure?.databaseForm === database.name ? failure.message : null}
									stepUp={failure?.databaseForm === database.name && failure.stepUp === true}
									onSettled={(result, name) => settled(result, name, settle)}
									{cancel}
								/>
							{/snippet}
						</FormDialog>
						{#if others.length > 0 && !off}
							<FormDialog
								id="move-database-{database.name}"
								label={t('move_open')}
								icon={ArrowRightLeft}
								title={t('move_open_title', { name: database.name })}
								description={t('move_open_about')}
								failed={failure?.databaseMove === database.name}
							>
								{#snippet children(settle, cancel)}
									<DatabaseMoveForm
										name={database.name}
										{others}
										action={actionUrlFrom(page.url, 'moveDatabase')}
										message={failure?.databaseMove === database.name ? failure.message : null}
										onSettled={settle}
										{cancel}
									/>
								{/snippet}
							</FormDialog>
						{/if}
						<FormDialog
							id="remove-database-{database.name}"
							label={t('db_remove')}
							icon={Trash2}
							variant="destructive"
							title={t('db_remove')}
							description={t('db_remove_confirm', { name: database.name })}
							failed={failure?.databaseRemove === database.name}
						>
							{#snippet children(settle, cancel)}
								<PasskeyRemoveForm
									action={actionUrlFrom(page.url, 'removeDatabase')}
									label={t('db_remove')}
									needs={t('db_remove_passkey')}
									name={database.name}
									message={failure?.databaseRemove === database.name ? (failure.message ?? null) : null}
									stepUp={failure?.databaseRemove === database.name && failure.stepUp === true}
									onSettled={settle}
									{cancel}
								/>
							{/snippet}
						</FormDialog>
					{/if}
				</div>
			</Card.Content>
		</Card.Root>
	{:else}
		{#if message == null}
			<p class="text-muted-foreground text-sm" data-databases-empty>{canAdmin ? t('db_none') : t('db_none_viewer')}</p>
		{/if}
	{/each}
</section>
