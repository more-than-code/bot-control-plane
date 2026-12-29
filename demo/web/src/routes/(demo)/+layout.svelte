<script lang="ts">
	import { untrack } from 'svelte';
	import { replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { AppFooter } from '@more-than-code/product-kit-web/app-footer';
	import { AppShell } from '@more-than-code/product-kit-web/app-shell';
	import { LanguageSwitch } from '@more-than-code/product-kit-web/i18n';
	import { createTheme, ThemeSwitch } from '@more-than-code/product-kit-web/theme';
	import { i18n, t } from '$lib/i18n';
	import { SITE_URL, SUPPORT_EMAIL } from '$lib/site';

	let { children } = $props();
	const theme = createTheme({ key: 'deploybot.theme' });

	// A language picked on the page takes the link's out of the address, or a reload would undo the choice.
	const opened = untrack(() => i18n.locale);
	$effect(() => {
		if (i18n.locale === opened || !page.url.searchParams.has('lang')) return;
		const rest = new URL(page.url);
		rest.searchParams.delete('lang');
		replaceState(rest, page.state);
	});
</script>

<AppShell width="wide" pathname={page.url.pathname}>
	{#snippet brand()}
		<a class="shrink-0 max-sm:flex max-sm:min-h-11 max-sm:items-center" href={SITE_URL} aria-label="Deploybot">
			<!-- On a phone the mark alone: the name does not fit beside the language and the theme. -->
			<img src="/brand/favicon.svg" alt="" class="size-8 sm:hidden" />
			<img src="/brand/lockup-light.svg" alt="" class="hidden h-7 w-auto sm:block dark:sm:hidden" />
			<img src="/brand/lockup-dark.svg" alt="" class="hidden h-7 w-auto dark:sm:block" />
		</a>
	{/snippet}
	{#snippet actions()}
		<LanguageSwitch {i18n} />
		<ThemeSwitch {theme} />
	{/snippet}
	{#snippet footer()}
		<AppFooter
			email={SUPPORT_EMAIL}
			links={[
				{ href: `${SITE_URL}/privacy`, label: t('privacy') },
				{ href: `${SITE_URL}/terms`, label: t('terms') }
			]}
		/>
	{/snippet}
	{@render children()}
</AppShell>
