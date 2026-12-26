<script lang="ts">
	import { invalidate } from '$app/navigation';
	import { page } from '$app/state';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SignInMethodsCard } from '@more-than-code/product-kit-web/sign-in-methods';
	import { ErrorState } from '@more-than-code/product-kit-web/state';
	import { addSignInMethod, removeSignInMethod, sessionEnded, type Provider } from '$lib/account';
	import { t } from '$lib/i18n';
	import { signinLocation } from '$lib/safe-next';
	import { switchAccount } from '$lib/switch-account';

	let { data } = $props();

	const PROVIDERS: Provider[] = ['github', 'google'];
	const reload = () => invalidate('app:sign-in-methods');

	/** Runs a call of the card, which words a refusal. A session that ended meanwhile goes to sign-in and back. */
	async function call<T>(run: () => Promise<T>): Promise<T> {
		try {
			return await run();
		} catch (err) {
			if (sessionEnded(err)) location.assign(signinLocation(page.url));
			throw err;
		}
	}

	async function remove(provider: string, password: string) {
		await call(() => removeSignInMethod(provider, password));
		await reload();
	}
</script>

<svelte:head>
	<title>{t('shell_sign_in_methods')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_sign_in_methods')} />
{#if data.methods}
	<SignInMethodsCard
		class="max-w-prose"
		methods={data.methods}
		providers={PROVIDERS.filter((provider) => data.offered?.[provider])}
		email={data.user?.email}
		passwordHref={data.offered?.email ? '/forgot' : undefined}
		refusal={data.refusal}
		onadd={async (provider, password) => location.assign(await call(() => addSignInMethod(provider, password)))}
		onremove={remove}
		onsigninagain={async () => location.assign(await switchAccount(fetch, page.url))}
	/>
{:else}
	<ErrorState message={data.message ?? ''} onretry={reload} />
{/if}
