<script lang="ts">
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { UserList } from '@more-than-code/product-kit-web/users';
	import MessageText from '$lib/components/MessageText.svelte';
	import { formatDay } from '$lib/format';
	import { t } from '$lib/i18n';
	import { timeZoneSource } from '$lib/time-zone';

	// Everyone with an account (docs/spec-users-page.md). View only; search and sorting stay in the browser.
	let { data } = $props();

	const zone = timeZoneSource();
</script>

<svelte:head>
	<title>{t('shell_users')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_users')} subtitle={t('shell_users_about')} />
{#if data.list}
	<UserList users={data.list.users} total={data.list.total} formatDate={(iso) => formatDay(iso, zone?.current)} />
{:else}
	<Notice tone="error"><MessageText text={data.message ?? ''} /></Notice>
{/if}
