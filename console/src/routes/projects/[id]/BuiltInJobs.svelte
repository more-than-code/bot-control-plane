<script lang="ts">
	import * as Table from '@more-than-code/product-kit-web/table';
	import { BUILT_INS, builtInName, type BuiltInJobsRow } from '$lib/built-in';
	import { SERVICES_CELL } from '$lib/catalog-copies';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import type { BuiltInSwitch as Off } from '$lib/api-types';
	import { t } from '$lib/i18n';
	import BuiltInOff from './BuiltInOff.svelte';
	import { jobGoing, jobKindText, jobOnRequest, jobSize, jobStateBadge, jobSubject, jobTime, jobWhy, type Job, type JobHost } from '$lib/jobs';

	/** Deploybot's own jobs of one entry (docs/spec-builtin-jobs.md): how the last one went and when the next one runs. Laid out as `BuiltInLines`. */
	let { row, off = null }: { row: BuiltInJobsRow; off?: Off | null } = $props();

	const jobs = $derived(row.jobs ?? []);
	const noMove = $derived(row.builtIn === 'database-jobs' && jobs.length > 0 && !jobs.some((job) => job.kind === 'move'));
	const noMoveNext = $derived(jobs.some((job) => job.off) ? '—' : t('job_on_request'));
	const keyOf = (job: Job) => [job.kind, job.name, job.host?.id, job.to_host?.id, job.created_at].join(' ');
</script>

{#snippet hostLink(host: JobHost)}
	<a class="text-primary min-w-0 break-words underline-offset-4 hover:underline" href="/hosts/{host.id}?tab=services">{host.name}</a>
{/snippet}

{#snippet hostsOf(job: Job)}
	{#if job.kind === 'copy'}
		{#if job.host}{@render hostLink(job.host)}{:else}{t('job_other_host')}{/if} → {#if job.to_host}{@render hostLink(job.to_host)}{:else}{t('job_other_host')}{/if}
	{:else if job.host}
		{@render hostLink(job.host)}
	{:else}
		{t('job_other_host')}
	{/if}
{/snippet}

{#snippet lastRun(job: Job)}
	{@const at = job.state === 'queued' ? null : jobTime(job)}
	{@const size = jobSize(job)}
	{#if at}
		{#if job.state === 'running'}{t('job_started')}{/if}
		<LocalTime iso={at} />{#if size}{' '}<span class="text-muted-foreground">· {size}</span>{/if}
	{:else}
		—
	{/if}
{/snippet}

{#snippet nextRun(job: Job)}
	{#if job.next_run_at}<LocalTime iso={job.next_run_at} />{:else if jobOnRequest(job)}{t('job_on_request')}{:else}—{/if}
{/snippet}

{#snippet stateOf(job: Job)}
	{@const badge = jobStateBadge(job.state)}
	{@const why = jobWhy(job)}
	<StatusBadge status={badge.tone} text={badge.text} />
	{#if why}<p class="text-muted-foreground mt-1 max-w-prose text-sm wrap-anywhere"><MessageText text={why} /></p>{/if}
{/snippet}

<div class="bg-muted/40 rounded-lg px-1 py-1" data-built-in-lines={row.builtIn}>
	<p class="text-muted-foreground px-2 pt-1 pb-2 text-sm">{t(BUILT_INS[row.builtIn].about)}</p>
	{#if off?.on === false}<p class="px-2 pb-2 text-sm"><BuiltInOff {off} /></p>{/if}
	{#if row.jobs == null}
		<p class="px-2 pb-2 text-sm">{t('job_unread')}</p>
	{:else if jobs.length > 0}
		<Table.Root aria-label={builtInName(row.builtIn)}>
			<Table.Header class="max-sm:hidden">
				<Table.Row class="border-b hover:bg-transparent">
					<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('job_column')}</Table.Head>
					<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('catalog_host')}</Table.Head>
					<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('copy_status')}</Table.Head>
					<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('job_last')}</Table.Head>
					<Table.Head class="text-muted-foreground h-8 text-xs font-normal">{t('job_next')}</Table.Head>
				</Table.Row>
			</Table.Header>
			<Table.Body>
				{#each jobs as job (keyOf(job))}
					<tr class="hover:bg-muted/50 border-b last:border-b-0" data-job="{job.kind} {job.name}" aria-busy={jobGoing(job)}>
						<td class={SERVICES_CELL.host}>
							<span class="break-words">{#if job.kind === 'copy'}{jobSubject(job)}{:else}{jobKindText(job.kind)} · {jobSubject(job)}{/if}</span>
							{#if job.mode}<span class="text-muted-foreground text-xs">{t(job.mode === 'final' ? 'job_final' : 'move_mode_rehearsal')}</span>{/if}
							<div class="mt-1 grid gap-1 text-sm sm:hidden">
								<div>{@render stateOf(job)}</div>
								<div class="text-muted-foreground">{@render hostsOf(job)}</div>
								{#if job.state !== 'never' && job.state !== 'queued'}<div class="text-muted-foreground">{t('job_last')}: {@render lastRun(job)}</div>{/if}
								<div class="text-muted-foreground">{t('job_next')}: {@render nextRun(job)}</div>
							</div>
						</td>
						<td class="{SERVICES_CELL.status} min-w-32 whitespace-normal">{@render hostsOf(job)}</td>
						<td class="{SERVICES_CELL.status} whitespace-normal">{@render stateOf(job)}</td>
						<td class={SERVICES_CELL.uptime}>{@render lastRun(job)}</td>
						<td class={SERVICES_CELL.uptime}>{@render nextRun(job)}</td>
					</tr>
				{/each}
				{#if noMove}
					{@const badge = jobStateBadge('never')}
					<tr class="hover:bg-muted/50" data-job="move">
						<td class={SERVICES_CELL.host}>
							{t('job_move')}
							<div class="mt-1 grid justify-items-start gap-1 text-sm sm:hidden">
								<StatusBadge status={badge.tone} text={badge.text} />
								<div class="text-muted-foreground">{t('job_next')}: {noMoveNext}</div>
							</div>
						</td>
						<td class={SERVICES_CELL.status}>—</td>
						<td class={SERVICES_CELL.status}><StatusBadge status={badge.tone} text={badge.text} /></td>
						<td class={SERVICES_CELL.uptime}>—</td>
						<td class={SERVICES_CELL.uptime}>{noMoveNext}</td>
					</tr>
				{/if}
			</Table.Body>
		</Table.Root>
	{/if}
</div>
