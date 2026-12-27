<script lang="ts">
	import { ForgotPasswordCard } from '@more-than-code/product-kit-web/sign-in';
	import { forgotPassword, withNext } from '$lib/account';
	import AccountFooter from '$lib/components/AccountFooter.svelte';
	import { t } from '$lib/i18n';

	let { data } = $props();
</script>

<svelte:head>
	<title>{t('auth_reset_password')} · Deploybot</title>
</svelte:head>

<ForgotPasswordCard onsubmit={forgotPassword} humanCheck={data.humanCheck} signInHref={withNext('/signin', data.next)}>
	{#snippet footer()}<AccountFooter />{/snippet}
</ForgotPasswordCard>
