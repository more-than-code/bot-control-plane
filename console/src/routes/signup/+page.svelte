<script lang="ts">
	import { SignUpCard } from '@more-than-code/product-kit-web/sign-in';
	import { providerLocation, register, resendVerification, withNext } from '$lib/account';
	import AccountFooter from '$lib/components/AccountFooter.svelte';
	import { t } from '$lib/i18n';

	let { data } = $props();
</script>

<svelte:head>
	<title>{t('auth_sign_up')} · Deploybot</title>
</svelte:head>

<SignUpCard
	methods={data.methods ?? undefined}
	refusal={data.refusal}
	ongithub={async () => location.assign(await providerLocation('github', data.next))}
	ongoogle={async () => location.assign(await providerLocation('google', data.next))}
	onsubmit={register}
	onresend={resendVerification}
	humanCheck={data.methods?.humanCheck}
	tellsOwner
	signInHref={withNext('/signin', data.next)}
	forgotHref={withNext('/forgot', data.next)}
>
	{#snippet footer()}<AccountFooter legal />{/snippet}
</SignUpCard>
