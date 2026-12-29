<script lang="ts">
	import { ActivityList } from '@more-than-code/product-kit-web/activity-list';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { RecordHeader } from '@more-than-code/product-kit-web/record-header';
	import { Stat, StatRow } from '@more-than-code/product-kit-web/stat';
	import ArrowRight from '@lucide/svelte/icons/arrow-right';
	import Check from '@lucide/svelte/icons/check';
	import Circle from '@lucide/svelte/icons/circle';
	import { accountTrail } from '$lib/account-trail';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatDay } from '$lib/format';
	import { t } from '$lib/i18n';
	import { roleName } from '$lib/roles';
	import type { ActivityProject } from '$lib/shape';
	import { timeZoneSource } from '$lib/time-zone';
	import { dayEntry, nextStep, STEPS, stuck } from '$lib/user-activity';

	// What one user did (docs/spec-user-activity.md), for the server's owner. View only.
	let { data } = $props();

	const zone = timeZoneSource();
	const now = Date.now();
	const day = (iso: string) => formatDay(iso, zone?.current);

	const activity = $derived(data.activity);
	const user = $derived(activity?.user);
	const name = $derived(user?.name || user?.email || t('uact_title'));
	const about = $derived(
		user
			? [
					user.name ? user.email : '',
					t('uact_joined', { date: day(user.joinedAt) }),
					user.lastUsedAt ? t('uact_used', { date: day(user.lastUsedAt) }) : t('uact_signed_out')
				]
					.filter(Boolean)
					.join(' · ')
			: ''
	);
	const next = $derived(user ? nextStep(user.progress) : null);
	const block = $derived(user ? stuck(user.progress, user.joinedAt, now, zone?.current) : null);
	const some = (count: number, text: string) => (count > 0 ? text : undefined);

	const columns = $derived<Column<ActivityProject>[]>([
		{ key: 'project', label: t('uact_project'), value: (row) => row.name, class: 'sm:whitespace-normal' },
		{ key: 'org', label: t('uact_org'), value: (row) => row.org, class: 'sm:whitespace-normal' },
		{ key: 'role', label: t('uact_role'), value: (row) => (row.role ? roleName(row.role) : '') },
		{ key: 'hosts', label: t('uact_hosts'), value: (row) => row.hosts, numeric: true },
		{ key: 'services', label: t('uact_services'), value: (row) => row.services, numeric: true },
		{ key: 'made', label: t('uact_made'), value: (row) => day(row.madeAt) }
	]);
</script>

<svelte:head>
	<title>{name} · Deploybot</title>
</svelte:head>

{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('shell_users'), href: '/users' }, { label: name })} />{/snippet}

{#snippet cell(row: ActivityProject, column: Column<ActivityProject>)}
	{#if column.key === 'project'}
		<span class="wrap-anywhere">{row.name}</span>{#if row.deleted}{' '}<Badge variant="outline">{t('uact_deleted')}</Badge>{/if}
	{:else}
		<span class="wrap-anywhere">{column.value?.(row) ?? ''}</span>
	{/if}
{/snippet}

{#if !activity || !user}
	<PageHeader title={name} {before} />
	<Notice tone="error"><MessageText text={data.message ?? ''} /></Notice>
{:else}
	{@const { counts } = activity}
	<div class="grid min-w-0 gap-8">
		<div class="grid min-w-0 gap-4">
			<RecordHeader title={name} {before}>
				{#snippet context()}{about}{/snippet}
			</RecordHeader>
			<ol aria-label={t('uact_steps')} class="border-border divide-border max-w-2xl divide-y rounded-lg border">
				{#each STEPS as step (step)}
					{@const date = activity.stepDates[step]}
					<li class="grid grid-cols-[6rem_minmax(0,1fr)_auto] items-center gap-3 px-4 py-2.5 text-sm" aria-current={step === next ? 'step' : undefined}>
						{#if date}
							<Badge tone="success"><Check />{t('uact_done')}</Badge>
						{:else if step === next}
							<Badge tone="info"><ArrowRight />{t('uact_now')}</Badge>
						{:else}
							<Badge variant="outline" tone="neutral"><Circle />{t('uact_not_yet')}</Badge>
						{/if}
						<span class={date || step === next ? 'font-medium' : 'text-muted-foreground'}>{t(`uact_step_${step}`)}</span>
						<span class="text-muted-foreground text-xs">{date ? day(date) : ''}</span>
					</li>
				{/each}
			</ol>
			{#if block}
				<Notice tone={user.progress.problem ? 'warning' : 'info'} class="max-w-2xl">
					<strong class="block font-medium">{block.title}</strong><span class="block">{block.text}</span>
				</Notice>
			{/if}
		</div>

		<section class="min-w-0">
			<PageHeader level={2} title={t('uact_numbers')} />
			<StatRow columns={3}>
				<Stat label={t('uact_orgs')} value={counts.orgs} />
				<Stat label={t('uact_projects')} value={counts.projects} />
				<Stat label={t('uact_hosts')} value={counts.hosts} hint={some(counts.hosts, t('uact_online', { count: counts.hosts_online }))} />
				<Stat label={t('uact_services')} value={counts.services} />
				<Stat label={t('uact_deploys_ok')} value={counts.deploys_ok} hint={some(counts.deploys_failed, t('uact_failed_count', { count: counts.deploys_failed }))} />
				<Stat label={t('uact_agents')} value={counts.agents} hint={some(activity.agents.length, t('uact_calls_itself', { names: activity.agents.join(', ') }))} />
			</StatRow>
		</section>

		<section class="min-w-0">
			<PageHeader level={2} title={t('uact_their_projects')} />
			{#if counts.projects > activity.projects.length}
				<Notice class="mb-3" text={t('uact_newest_projects', { count: activity.projects.length })} />
			{/if}
			<DataTable rows={activity.projects} {columns} {cell} rowKey={(row) => String(activity.projects.indexOf(row))} label={t('uact_their_projects')} empty={t('uact_no_projects')} />
		</section>

		<section class="min-w-0">
			<PageHeader level={2} title={t('uact_days')} />
			<ActivityList entries={activity.days.map(dayEntry)} limit={7} emptyText={t('uact_no_days')} class="border-border rounded-lg border" />
			<p class="text-muted-foreground mt-6 max-w-prose text-xs">{t('uact_never')}</p>
		</section>
	</div>
{/if}
