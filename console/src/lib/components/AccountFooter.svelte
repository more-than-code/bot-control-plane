<script lang="ts">
	import { LanguageSwitch } from '@more-than-code/product-kit-web/i18n';
	import { i18n, t, textParts } from '$lib/i18n';
	import { SITE_URL } from '$lib/site-url';

	/** Under the card of an account page: the language, and the terms (`legal`) where an account starts. */
	let { legal = false }: { legal?: boolean } = $props();
	// Same link style as the app-shell footer.
	const legalLink =
		'rounded-sm underline underline-offset-4 hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring';
</script>

<div class="flex flex-col items-start gap-4">
	{#if legal}
		<p>
			{#each textParts('auth_legal') as part, index (index)}{#if part.name === 'terms'}<a class={legalLink} href="{SITE_URL}/terms">{t('auth_terms')}</a>{:else if part.name}<a class={legalLink} href="{SITE_URL}/privacy">{t('auth_privacy')}</a>{:else}{part.text}{/if}{/each}
		</p>
	{/if}
	<LanguageSwitch {i18n} />
</div>
