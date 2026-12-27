<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SignInCard } from '@more-than-code/product-kit-web/sign-in';
	import { ErrorState } from '@more-than-code/product-kit-web/state';
	import { providerLocation, resendVerification, SIGN_IN_METHODS_PAGE, signIn, withNext } from '$lib/account';
	import AccountFooter from '$lib/components/AccountFooter.svelte';
	import { t } from '$lib/i18n';

	let { data } = $props();
</script>

<svelte:head>
	<title>{t('auth_sign_in')} · Deploybot</title>
</svelte:head>

{#if data.methods}
	<SignInCard
		methods={data.methods}
		refusal={data.refusal}
		signInFirst={{ provider: data.refused, opensMethods: data.next === SIGN_IN_METHODS_PAGE }}
		ongithub={async () => location.assign(await providerLocation('github', data.next))}
		ongoogle={async () => location.assign(await providerLocation('google', data.next))}
		onsubmit={async (values) => location.assign(await signIn(values, data.next))}
		onresend={resendVerification}
		humanCheck={data.methods.humanCheck}
		signUpHref={withNext('/signup', data.next)}
		forgotHref={withNext('/forgot', data.next)}
	>
		{#snippet footer()}<AccountFooter legal />{/snippet}
	</SignInCard>
{:else}
	<PageBody width="narrow">
		<PageHeader title={t('auth_sign_in')} />
		<ErrorState message={t('auth_unavailable')} onretry={invalidateAll} />
		<AccountFooter />
	</PageBody>
{/if}
