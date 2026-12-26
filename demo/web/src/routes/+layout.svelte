<script lang="ts">
	import { page } from '$app/state';
	import { AppFooter } from '@more-than-code/product-kit-web/app-footer';
	import { AppShell } from '@more-than-code/product-kit-web/app-shell';
	import { createTheme, ThemeSwitch } from '@more-than-code/product-kit-web/theme';
	import { SITE_URL, SUPPORT_EMAIL } from '$lib/site';
	import '../app.css';

	let { children } = $props();
	const theme = createTheme({ key: 'deploybot.theme' });
</script>

<AppShell width="wide" pathname={page.url.pathname}>
	{#snippet brand()}
		<a class="shrink-0 max-sm:flex max-sm:min-h-11 max-sm:items-center" href={SITE_URL} aria-label="Deploybot">
			<img src="/brand/lockup-light.svg" alt="" class="h-7 w-auto dark:hidden" />
			<img src="/brand/lockup-dark.svg" alt="" class="hidden h-7 w-auto dark:block" />
		</a>
	{/snippet}
	{#snippet actions()}<ThemeSwitch {theme} />{/snippet}
	{#snippet footer()}
		<AppFooter
			email={SUPPORT_EMAIL}
			links={[
				{ href: `${SITE_URL}/privacy`, label: 'Privacy' },
				{ href: `${SITE_URL}/terms`, label: 'Terms' }
			]}
		/>
	{/snippet}
	{@render children()}
</AppShell>
