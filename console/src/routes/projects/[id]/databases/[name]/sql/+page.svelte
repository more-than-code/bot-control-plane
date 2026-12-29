<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount, tick } from 'svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Textarea } from '@more-than-code/product-kit-web/textarea';
	import * as ToggleGroup from '@more-than-code/product-kit-web/toggle-group';
	import { apiCall, failureMessage, isSignedOut } from '$lib/api';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import SqlOutcomeView from '$lib/components/SqlOutcomeView.svelte';
	import SqlRunState from '$lib/components/SqlRunState.svelte';
	import { t, textParts } from '$lib/i18n';
	import { preparePrompt } from '$lib/passkey';
	import { PasskeyPrompt, PasskeyStep } from '$lib/passkey-step.svelte';
	import { signinLocation } from '$lib/safe-next';
	import { followSqlRun, startedRun } from '$lib/sql-run';
	import { SQL_MAX, sqlWrites, tableName, tableSelect, type SqlOutcome, type SqlRun, type SqlTable } from '$lib/sql-shape';
	import { toastSqlAccessEnded } from '$lib/success-toast';

	// SQL on one database (docs/spec-sql-runs.md, "The SQL page").
	let { data } = $props();

	const name = $derived(page.params.name ?? '');
	const base = $derived(`/v1/projects/${page.params.id}/databases/${name}`);
	const databasesHref = $derived(`/projects/${page.params.id}?tab=databases`);
	const overview = $derived(data.overview);

	let sql = $state('');
	/** Whether the next run may change data. Every page starts with reading, and so does what follows a kept run. */
	let mode = $state<'read' | 'change'>('read');
	const changing = $derived(mode === 'change');
	const login = $derived(changing ? overview?.change_login : overview?.login);
	/** What runs now, and the state the API last gave. */
	let going = $state<{ kind: SqlRun['kind']; state: SqlRun['state'] } | null>(null);
	let message = $state('');
	let outcome = $state.raw<SqlOutcome | null>(null);
	let tables = $state.raw<{ items: SqlTable[]; cut: boolean } | null>(null);
	let ending = $state(false);

	const step = new PasskeyStep();
	/** Keeping a change asks each time. */
	const keep = new PasskeyPrompt(() => preparePrompt('sql_change', `${page.params.id}/${name}`));
	const busy = $derived(going != null || step.waiting || keep.waiting);
	let gone = false;
	onMount(() => {
		if (data.overview) void step.start();
		return () => {
			gone = true;
		};
	});

	function failed(err: unknown) {
		if (isSignedOut(err)) location.assign(signinLocation(page.url));
		else message = failureMessage(err);
	}

	function choose(next: string) {
		if (next !== 'read' && next !== 'change') return;
		mode = next;
		if (changing && !keep.ready) void keep.start();
	}

	/** Starts one run and looks at it until it ends. The API gives its rows once, so they stay in this page only. */
	async function start(kind: SqlRun['kind']) {
		if (busy) return;
		const credential = kind === 'change' ? await keep.ask() : null;
		if (kind === 'change' ? !credential : !(await step.pass())) return;
		message = '';
		going = { kind, state: 'queued' };
		try {
			const body = { sql, mode: kind, ...(credential ? { credential } : {}) };
			const made = kind === 'tables' ? await apiCall(fetch, `${base}/tables`) : await apiCall(fetch, `${base}/sql`, { method: 'POST', body });
			const run = await followSqlRun(startedRun(made), (state) => (going = { kind, state }), () => gone);
			if (!run) return;
			if (kind === 'tables' && run.state === 'succeeded' && !run.rows_gone) tables = { items: run.tables, cut: run.tables_cut };
			else outcome = run;
			if (kind === 'change' && run.state === 'succeeded') mode = 'read';
			await invalidateAll();
		} catch (err) {
			failed(err);
		} finally {
			going = null;
			if (kind === 'change' && !gone) void keep.start();
		}
		if (kind === 'tables' || gone) return;
		await tick();
		document.getElementById('sql-result')?.focus();
	}

	async function put(text: string) {
		sql = text;
		await tick();
		const box = document.getElementById('sql-text');
		box?.scrollIntoView({ block: 'center' });
		box?.focus();
	}

	function keydown(event: KeyboardEvent) {
		if (event.key !== 'Enter' || !(event.ctrlKey || event.metaKey) || !sql.trim()) return;
		event.preventDefault();
		void start(changing ? 'try' : 'read');
	}

	async function endAccess(id: string) {
		ending = true;
		message = '';
		try {
			await apiCall(fetch, `/v1/sql-requests/${id}/end`, { method: 'POST', body: {} });
			toastSqlAccessEnded();
			await invalidateAll();
		} catch (err) {
			failed(err);
		} finally {
			ending = false;
		}
	}

	const tableColumns = $derived<Column<SqlTable>[]>([
		{ key: 'table', label: t('sql_table'), value: tableName, class: 'align-top whitespace-normal wrap-anywhere' },
		{ key: 'columns', label: t('sql_columns'), value: (table) => table.columns.join(', '), class: 'align-top whitespace-normal wrap-anywhere text-muted-foreground' }
	]);
	const runColumns = $derived<Column<SqlRun>[]>([
		{ key: 'sql', label: t('sql_statement'), value: (run) => run.sql, class: 'align-top whitespace-normal wrap-anywhere sm:min-w-64' },
		{ key: 'who', label: t('sql_who'), value: (run) => run.person, class: 'align-top whitespace-normal wrap-anywhere sm:min-w-40' },
		{ key: 'when', label: t('db_when'), value: (run) => run.created_at, class: 'align-top' },
		{ key: 'result', label: t('db_result'), value: (run) => run.state, class: 'align-top whitespace-normal wrap-anywhere sm:min-w-40' }
	]);
	function again(run: SqlRun) {
		if (run.kind === 'tables') return;
		choose(sqlWrites(run.kind) ? 'change' : 'read');
		void put(run.sql);
	}
</script>

<svelte:head>
	<title>{t('sql_title')} · {name} · Deploybot</title>
</svelte:head>

{#snippet before()}
	<Breadcrumbs items={[{ label: data.project ?? t('common_project'), href: `/projects/${page.params.id}` }, { label: t('db_title'), href: databasesHref }, { label: name }]} />
{/snippet}

<PageHeader title={t('sql_open_name', { name })} subtitle={t('sql_about')} {before} />

{#if !overview}
	<Notice tone="error">{#if data.refused}{t('sql_only_admins')}{:else}<MessageText text={data.message ?? ''} />{/if}</Notice>
{:else}
	<div class="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-8">
		<section class="grid min-w-0 gap-3">
			<ToggleGroup.Root type="single" variant="outline" class="max-w-full" aria-label={t('sql_mode')} disabled={busy} bind:value={() => mode, choose}>
				<ToggleGroup.Item value="read">{t('sql_mode_read')}</ToggleGroup.Item>
				<ToggleGroup.Item value="change">{t('sql_mode_change')}</ToggleGroup.Item>
			</ToggleGroup.Root>
			{#if login}
				<p class="text-muted-foreground text-sm wrap-anywhere">{t('sql_login')}: {t(login.which === 'read' ? 'sql_login_read' : 'sql_login_full', { ref: login.ref })}</p>
				{#if login.privileged}
					<Notice tone="error">{t(changing ? 'sql_privileged_change' : 'sql_privileged')}</Notice>
				{/if}
			{/if}
			{#if changing}
				<Notice tone="warning">{t('sql_change_about')}</Notice>
			{/if}
			{#if overview.blocked}
				<Notice tone="warning">{#each textParts('sql_blocked') as part, index (index)}{#if part.name}<MessageText text={overview.blocked.msg} />{:else}{part.text}{/if}{/each}</Notice>
			{/if}
			{#each overview.access as access, row (row)}
				<Notice tone="info">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<!-- The app chose its name: plain text, never a link. -->
						<span class="min-w-0 wrap-anywhere">{#each textParts('sql_access_line', { agent: access.client_name || t('prot_an_agent') }) as part, index (index)}{#if part.name}<LocalTime iso={access.until} />{:else}{part.text}{/if}{/each}</span>
						{#if access.id}
							<Button type="button" size="sm" variant="outline" disabled={ending} aria-label={t('sql_access_end_name', { agent: access.client_name || t('prot_an_agent') })} onclick={() => endAccess(access.id)}>{t('sql_access_end')}</Button>
						{/if}
					</div>
				</Notice>
			{/each}
			<div class="grid gap-1.5">
				<Label for="sql-text">{t('sql_text')}</Label>
				<Textarea
					id="sql-text"
					bind:value={sql}
					onkeydown={keydown}
					maxlength={SQL_MAX}
					rows={6}
					class="field-sizing-fixed resize-y font-mono"
					autocomplete="off"
					autocapitalize="none"
					spellcheck="false"
					translate="no"
					aria-describedby="sql-text-help"
				/>
				<p id="sql-text-help" class="text-muted-foreground text-sm">{t(changing ? 'sql_text_help_change' : 'sql_text_help')}</p>
			</div>
			<PasskeyNote {step} {busy} needs={t('sql_needs')} onAdded={() => void (changing && keep.start())} />
			{#if changing && step.need !== 'add'}
				<PasskeyNote step={keep} {busy} asks={t('sql_keep_asks')} needs={t('sql_needs')} />
			{/if}
			<div class="flex flex-wrap items-center gap-3">
				{#if changing}
					<Button type="button" disabled={busy || !step.ready || sql.trim() === ''} onclick={() => start('try')}>{t('sql_try')}</Button>
					<Button type="button" variant="destructive" disabled={busy || !keep.ready || sql.trim() === ''} onclick={() => start('change')}>{t('sql_keep')}</Button>
				{:else}
					<Button type="button" disabled={busy || !step.ready || sql.trim() === ''} onclick={() => start('read')}>{t('sql_run')}</Button>
				{/if}
				<Button type="button" variant="outline" disabled={busy || !step.ready} onclick={() => start('tables')}>{t('sql_tables_show')}</Button>
				<span class="text-muted-foreground text-sm" role="status">{going ? t(going.state === 'running' ? 'sql_running' : 'sql_waiting') : ''}</span>
			</div>
		</section>

		{#if message || outcome}
			<div id="sql-result" tabindex="-1" class="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-6 outline-none">
				{#if message}
					<Notice tone="error"><MessageText text={message} /></Notice>
				{/if}
				{#if outcome}
					<SqlOutcomeView {outcome} />
				{/if}
			</div>
		{/if}

		{#if tables}
			<section class="min-w-0">
				<PageHeader level={2} title={t('sql_tables')} subtitle={t('sql_tables_about')} />
				{#if tables.cut}<Notice class="mb-3" text={t('sql_tables_cut')} />{/if}
				<DataTable
					rows={tables.items}
					columns={tableColumns}
					rowKey={(table) => JSON.stringify([table.schema, table.name])}
					rowOpenLabel={(table) => t('sql_table_use', { table: tableName(table) })}
					onrowclick={(table) => void put(tableSelect(table))}
					label={t('sql_tables')}
					empty={t('sql_tables_none')}
					pageSize={20}
				/>
			</section>
		{/if}

		<section class="min-w-0">
			<PageHeader level={2} title={t('sql_history')} subtitle={t('sql_history_about')} />
			<DataTable rows={overview.runs} columns={runColumns} rowKey={(run) => run.id} rowOpenLabel={() => t('sql_history_use')} onrowclick={again} label={t('sql_history')} empty={t('sql_history_none')} pageSize={10}>
				{#snippet cell(run, column)}
					{#if column.key === 'sql'}
						{#if run.kind === 'tables'}{t('sql_list_tables')}{:else}<code class="line-clamp-3 font-mono text-xs font-normal whitespace-pre-wrap" translate="no">{run.sql}</code>{/if}
					{:else if column.key === 'who'}
						{run.via === 'mcp' ? t('sql_by_agent', { agent: run.client_name || t('prot_an_agent'), person: run.person || t('sql_by_gone') }) : run.person || t('sql_by_gone')}
					{:else if column.key === 'when'}
						<LocalTime iso={run.created_at} />
					{:else}
						<SqlRunState {run} />
					{/if}
				{/snippet}
			</DataTable>
		</section>
	</div>
{/if}
