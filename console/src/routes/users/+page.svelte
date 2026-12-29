<script lang="ts">
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import type { Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { UserList } from '@more-than-code/product-kit-web/users';
	import { accountTrail } from '$lib/account-trail';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatDay } from '$lib/format';
	import { t } from '$lib/i18n';
	import type { ServerUser } from '$lib/shape';
	import { timeZoneSource } from '$lib/time-zone';
	import { gotToNote, gotToText } from '$lib/user-activity';

	// Everyone with an account (docs/spec-users-page.md) and how far each got (docs/spec-user-activity.md). View only;
	// search and sorting stay in the browser.
	let { data } = $props();

	const zone = timeZoneSource();
	const now = Date.now();

	const columns = $derived<Column<ServerUser>[]>([
		{ key: 'got-to', label: t('uact_got_to'), value: (user) => user.progress?.reached.length, sortable: true, firstDir: 'desc', class: 'sm:min-w-64 sm:whitespace-normal' },
		{ key: 'hosts', label: t('uact_hosts'), value: (user) => user.progress?.hosts, numeric: true, sortable: true, firstDir: 'desc' },
		{ key: 'deploys', label: t('uact_deploys'), value: (user) => user.progress?.deploysOk, numeric: true, sortable: true, firstDir: 'desc' }
	]);
</script>

<svelte:head>
	<title>{t('shell_users')} · Deploybot</title>
</svelte:head>

{#snippet cell(user: ServerUser, column: Column<ServerUser>)}
	{#if column.key !== 'got-to'}
		{column.value?.(user) ?? ''}
	{:else if user.progress}
		<span class="block">{gotToText(user.progress)}</span>
		<span class={['block text-xs', user.progress.problem ? 'text-destructive' : 'text-muted-foreground']}>{gotToNote(user.progress, user.joinedAt, now)}</span>
	{/if}
{/snippet}

<PageHeader title={t('shell_users')} subtitle={t('shell_users_about')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('shell_users') })} />{/snippet}
</PageHeader>
{#if data.list}
	<UserList
		users={data.list.users}
		total={data.list.total}
		{columns}
		{cell}
		actions={(user) => [{ key: 'activity', label: t('uact_see'), href: `/users/${user.id}` }]}
		formatDate={(iso) => formatDay(iso, zone?.current)}
	/>
{:else}
	<Notice tone="error"><MessageText text={data.message ?? ''} /></Notice>
{/if}
