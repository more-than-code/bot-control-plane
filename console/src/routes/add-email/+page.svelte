<script lang="ts">
	import { goto } from '$app/navigation';
	import { SetPasswordCard } from '@more-than-code/product-kit-web/sign-in';
	import { confirmEmailMethod, inspectEmailMethod, SIGN_IN_METHODS_PAGE } from '$lib/account';
	import AccountFooter from '$lib/components/AccountFooter.svelte';
	import { t } from '$lib/i18n';

	/** This session stays, so the person goes to the list, which now has the address. */
	async function finish(values: { token: string; password: string }) {
		await confirmEmailMethod(values);
		await goto(SIGN_IN_METHODS_PAGE);
	}
</script>

<svelte:head>
	<title>{t('auth_add_email')} · Deploybot</title>
</svelte:head>

<!-- The link mailed to a second address (`/add-email#<token>`, docs/spec-second-sign-in-email.md). Signed out, the card says to sign in first. -->
<SetPasswordCard purpose="add" oninspect={inspectEmailMethod} onsubmit={finish} methodsHref={SIGN_IN_METHODS_PAGE} signInHref="/signin">
	{#snippet footer()}<AccountFooter />{/snippet}
</SetPasswordCard>
