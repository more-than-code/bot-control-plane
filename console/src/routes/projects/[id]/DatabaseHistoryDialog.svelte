<script lang="ts">
	import History from '@lucide/svelte/icons/history';
	import { goto } from '$app/navigation';
	import { Button, buttonVariants } from '@more-than-code/product-kit-web/button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import DatabaseRunState from '$lib/components/DatabaseRunState.svelte';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { backupText, comparedText, leftOut, type DatabaseRun } from '$lib/database-shape';
	import { postAction } from '$lib/forms';
	import { t, type TextKey } from '$lib/i18n';

	/** The newest backups, restore tests and restores of one database, read when it opens. */
	let { name, action, restoreAction = null }: { name: string; action: string; /** Null when the person may not restore. */ restoreAction?: string | null } = $props();

	let runs = $state.raw<DatabaseRun[] | null>(null);
	let message = $state<string | null>(null);
	let reading = 0;

	async function load() {
		const turn = ++reading;
		runs = null;
		message = null;
		const form = new FormData();
		form.set('name', name);
		let read: DatabaseRun[] | null = null;
		let failure: string | null = null;
		try {
			const result = await postAction(action, form);
			if (result.type === 'redirect') return void goto(result.location);
			const data = result.type === 'success' || result.type === 'failure' ? result.data : null;
			read = (data?.runs as DatabaseRun[] | null | undefined) ?? null;
			failure = read ? null : ((data?.message as string | null | undefined) ?? t('api_unavailable'));
		} catch {
			failure = t('api_unavailable');
		}
		// A read from before the dialog closed and opened again does not count.
		if (turn !== reading) return;
		runs = read;
		message = failure;
	}

	let opening = $state(false);
	/** Makes a restore request for one backup and opens the page where it is confirmed. */
	async function restore(run: DatabaseRun) {
		if (opening || restoreAction == null) return;
		opening = true;
		const form = new FormData();
		form.set('name', name);
		form.set('run', run.id);
		try {
			const result = await postAction(restoreAction, form);
			if (result.type === 'redirect') return void goto(result.location);
			message = ((result.type === 'failure' ? result.data?.message : null) as string | null | undefined) ?? t('api_unavailable');
		} catch {
			message = t('api_unavailable');
		} finally {
			opening = false;
		}
	}

	const KIND = { backup: 'db_kind_backup', test: 'db_kind_test', restore: 'db_kind_restore', check: 'move_kind_check' } as const satisfies Record<DatabaseRun['kind'], TextKey>;

	const columns = $derived<Column<DatabaseRun>[]>([
		{ key: 'when', label: t('db_when'), value: (run) => run.created_at, class: 'whitespace-normal sm:min-w-48' },
		{ key: 'result', label: t('db_result'), value: (run) => run.state, class: 'whitespace-normal wrap-anywhere sm:min-w-36' },
		{ key: 'size', label: t('db_size'), value: (run) => (run.state === 'succeeded' && run.kind !== 'test' && run.kind !== 'check' ? run.bytes : null), class: 'whitespace-normal wrap-anywhere' }
	]);
</script>

<Dialog.Root onOpenChange={(open) => open && void load()}>
	<Dialog.Trigger class={buttonVariants({ variant: 'outline' })}>
		<History class="size-4" />
		{t('db_history')}
	</Dialog.Trigger>
	<Dialog.Content class="flex max-h-[calc(100dvh-2rem)] flex-col overflow-y-auto sm:max-w-2xl">
		<Dialog.Header class="pr-8">
			<Dialog.Title class="break-words">{t('db_history_title', { name })}</Dialog.Title>
			<Dialog.Description>{t('db_history_about')}</Dialog.Description>
		</Dialog.Header>
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{/if}
		{#if runs == null}
			{#if message == null}
			<p class="text-muted-foreground text-sm" role="status">{t('snippet_loading')}</p>{/if}
		{:else}
			<DataTable rows={runs} {columns} rowKey={(run) => run.id} label={t('db_history_title', { name })} empty={t('db_history_none')} pageSize={10} expandable={(run) => run.log_tail.length > 0}>
				{#snippet cell(run, column)}
					{#if column.key === 'when'}
						<span class="grid gap-1">
							<span>{t(KIND[run.kind])}</span>
							<LocalTime iso={run.created_at} />
							{#if run.source_at}<span class="text-muted-foreground">{t('db_from_backup')} <LocalTime iso={run.source_at} /></span>{/if}
						</span>
					{:else if column.key === 'result'}
						<DatabaseRunState {run} />
					{:else if run.kind === 'test' ? run.state === 'succeeded' : run.bytes > 0}
						<span class="grid justify-items-start gap-1">
							{#if run.kind !== 'backup' && run.state === 'succeeded'}<span>{comparedText(run)}</span>{/if}
							{#if run.kind !== 'test'}<span>{backupText(run)}</span>{/if}
							{#if run.kind !== 'test' && !run.stored}<span class="text-muted-foreground">{t('db_deleted_file')}</span>{/if}
							{#each leftOut(run) as line (line)}<span class="text-muted-foreground wrap-anywhere">{line}</span>{/each}
							{#if run.stored && restoreAction != null}
								<Button variant="outline" size="sm" disabled={opening} onclick={() => void restore(run)}>{t(run.kind === 'restore' ? 'db_undo' : 'db_restore_one')}</Button>
							{/if}
						</span>
					{/if}
				{/snippet}
				{#snippet detail(run)}
					<!-- The job's own output: plain text, never a link. -->
					<pre class="bg-muted max-h-60 overflow-auto rounded-md p-2 font-mono text-xs break-words whitespace-pre-wrap">{run.log_tail.join('\n')}</pre>
				{/snippet}
			</DataTable>
		{/if}
		<div>
			<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('run_close')}</Dialog.Close>
		</div>
	</Dialog.Content>
</Dialog.Root>
