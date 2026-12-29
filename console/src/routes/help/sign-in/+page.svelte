<script lang="ts">
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SignInMethodsHelp } from '@more-than-code/product-kit-web/sign-in-methods';
	import { accountTrail } from '$lib/account-trail';
	import { offeredProviders, SIGN_IN_METHODS_PAGE } from '$lib/account';
	import { t } from '$lib/i18n';

	let { data } = $props();
</script>

<svelte:head>
	<title>{t('auth_sign_in_help')} · Deploybot</title>
</svelte:head>

<!-- Signed in, it is opened from Sign-in methods; signed out, nothing is above it. -->
<PageHeader title={t('auth_sign_in_help')}>
	{#snippet before()}{#if data.user}<Breadcrumbs items={accountTrail({ label: t('shell_sign_in_methods'), href: SIGN_IN_METHODS_PAGE }, { label: t('auth_sign_in_help') })} />{/if}{/snippet}
</PageHeader>
<SignInMethodsHelp providers={offeredProviders(data.methods)} />
