<script lang="ts">
	import { enhance } from '$lib/forms';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { SITE_URL } from '$lib/site-url';

	let { data, form } = $props();
	const next = $derived(form?.next ?? data.next);
	// Same link style as the app-shell footer.
	const legalLink =
		'rounded-sm underline underline-offset-4 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';
</script>

<svelte:head>
	<title>Sign in · Deploybot</title>
</svelte:head>

<PageHeader title="Sign in" />
{#if form?.message}
	<Notice tone="error">{form.message}</Notice>
{/if}
<form method="POST" class="mt-4" use:enhance>
	<Input type="hidden" name="next" value={next} />
	<Button type="submit">Sign in with Google</Button>
</form>
<p class="text-muted-foreground mt-4 text-sm">
	By continuing you agree to the <a class={legalLink} href="{SITE_URL}/terms">Terms of Service</a> and
	acknowledge the <a class={legalLink} href="{SITE_URL}/privacy">Privacy Policy</a>.
</p>
