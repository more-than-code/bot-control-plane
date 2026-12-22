<script lang="ts">
	import { enhance } from '$lib/forms';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { LanguageSwitch } from '@more-than-code/product-kit-web/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import { i18n, t, textParts } from '$lib/i18n';
	import { SITE_URL } from '$lib/site-url';

	let { data, form } = $props();
	const next = $derived(form?.next ?? data.next);
	// Same link style as the app-shell footer.
	const legalLink =
		'rounded-sm underline underline-offset-4 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';
</script>

<svelte:head>
	<title>{t('auth_sign_in')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('auth_sign_in')} />
{#if form?.message}
	<Notice tone="error"><MessageText text={form.message} /></Notice>
{/if}
<form method="POST" class="mt-4" use:enhance>
	<Input type="hidden" name="next" value={next} />
	<Button type="submit">{t('auth_sign_in_google')}</Button>
</form>
<p class="text-muted-foreground mt-4 text-sm">
	{#each textParts('auth_legal') as part, index (index)}{#if part.name === 'terms'}<a class={legalLink} href="{SITE_URL}/terms">{t('auth_terms')}</a>{:else if part.name}<a class={legalLink} href="{SITE_URL}/privacy">{t('auth_privacy')}</a>{:else}{part.text}{/if}{/each}
</p>
<div class="mt-4"><LanguageSwitch {i18n} /></div>
