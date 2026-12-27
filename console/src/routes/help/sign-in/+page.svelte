<script lang="ts">
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SignInMethodsHelp } from '@more-than-code/product-kit-web/sign-in-methods';
	import { offeredProviders } from '$lib/account';
	import { t } from '$lib/i18n';

	let { data } = $props();
</script>

<svelte:head>
	<title>{t('auth_sign_in_help')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('auth_sign_in_help')} />
<SignInMethodsHelp providers={offeredProviders(data.methods)} />
