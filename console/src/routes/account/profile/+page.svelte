<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { ProfileCard } from '@more-than-code/product-kit-web/profile';
	import { accountTrail } from '$lib/account-trail';
	import { SIGN_IN_METHODS_PAGE } from '$lib/account';
	import { apiCall, isSignedOut, type CallInit } from '$lib/api';
	import { t } from '$lib/i18n';
	import { signinLocation } from '$lib/safe-next';
	import OwnActivity from './OwnActivity.svelte';

	// Account, Profile (api-v1 v1.123, docs/spec-profile-page.md). The person comes with the session (`GET /v1/me`, the
	// layout load), so a save reads that again and the account menu changes with the card.
	let { data } = $props();

	/** Makes a change and reads the person again. The card words a refusal; a session that ended goes to sign-in and back. */
	async function save(path: string, init: CallInit) {
		try {
			await apiCall(fetch, path, init);
		} catch (err) {
			if (isSignedOut(err)) location.assign(signinLocation(page.url));
			throw err;
		}
		await invalidateAll();
	}
</script>

<svelte:head>
	<title>{t('shell_profile')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_profile')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('shell_profile') })} />{/snippet}
</PageHeader>
<div class="grid min-w-0 gap-8">
	{#if data.user}
		<ProfileCard
			class="max-w-prose"
			name={data.user.name}
			picture={data.user.avatarUrl}
			email={data.user.email}
			methodsHref={SIGN_IN_METHODS_PAGE}
			onsavename={(name) => save('/v1/me/profile', { method: 'PUT', body: { name } })}
			onsavepicture={(picture) => save('/v1/me/avatar', { method: 'PUT', blob: picture })}
			onremovepicture={() => save('/v1/me/avatar', { method: 'DELETE' })}
		/>
	{/if}
	<OwnActivity />
</div>
