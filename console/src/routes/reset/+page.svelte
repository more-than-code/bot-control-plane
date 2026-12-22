<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { SetPasswordCard } from '@more-than-code/product-kit-web/sign-in';
	import { inspectReset, resetPassword } from '$lib/account';
	import AccountFooter from '$lib/components/AccountFooter.svelte';
	import { t } from '$lib/i18n';

	/** A reset ends every session, this browser's too: read the user again, or sign-in would take them for signed in. */
	async function reset(values: { token: string; password: string }) {
		await resetPassword(values);
		await invalidateAll();
	}
</script>

<svelte:head>
	<title>{t('auth_choose_new_password')} · Deploybot</title>
</svelte:head>

<!-- The reset mail's link (`/reset#<token>`). -->
<SetPasswordCard purpose="reset" oninspect={inspectReset} onsubmit={reset} forgotHref="/forgot" signInHref="/signin">
	{#snippet footer()}<AccountFooter />{/snippet}
</SetPasswordCard>
