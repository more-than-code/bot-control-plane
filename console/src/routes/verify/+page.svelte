<script lang="ts">
	import { SetPasswordCard } from '@more-than-code/product-kit-web/sign-in';
	import { inspectVerification, resendVerification, verify } from '$lib/account';
	import AccountFooter from '$lib/components/AccountFooter.svelte';
	import { t } from '$lib/i18n';

	let { data } = $props();
</script>

<svelte:head>
	<title>{t('auth_choose_password')} · Deploybot</title>
</svelte:head>

<!-- The sign-up mail's link (`/verify#<token>`). The card reads the token and takes it out of the address. -->
<SetPasswordCard
	purpose="verify"
	oninspect={inspectVerification}
	onsubmit={async (values) => location.assign(await verify(values))}
	onresend={resendVerification}
	humanCheck={data.humanCheck}
	signInHref="/signin"
>
	{#snippet footer()}<AccountFooter />{/snippet}
</SetPasswordCard>
