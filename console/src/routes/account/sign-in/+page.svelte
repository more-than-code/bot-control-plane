<script lang="ts">
	import { invalidate } from '$app/navigation';
	import { page } from '$app/state';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { SignInMethodsCard } from '@more-than-code/product-kit-web/sign-in-methods';
	import { ErrorState } from '@more-than-code/product-kit-web/state';
	import { accountTrail } from '$lib/account-trail';
	import { addEmailMethod, addSignInMethod, EMAIL_METHOD, offeredProviders, removeSignInMethod, sessionEnded } from '$lib/account';
	import { t } from '$lib/i18n';
	import { preparePrompt } from '$lib/passkey';
	import { confirmStep } from '$lib/passkey-gate';
	import { signinLocation } from '$lib/safe-next';
	import { switchAccount } from '$lib/switch-account';

	let { data } = $props();

	const reload = () => invalidate('app:sign-in-methods');

	/** Counts the questions the person closed: the card has no text for that, so it starts afresh instead. */
	let closed = $state(0);

	const label = (provider: string) => (provider === 'github' ? 'GitHub' : provider === 'google' ? 'Google' : provider);

	/** Someone with a passkey answers it for each change (api-v1 v1.103); the card then needs no password. The question names `method`. */
	async function answer(provider: string, remove: boolean, method = label(provider)) {
		if (!data.passkey) return undefined;
		const credential = await confirmStep({
			title: t(remove ? 'signm_remove_title' : 'signm_add_title', { method }),
			message: t('pkgate_message_once'),
			confirmLabel: t('passkey_confirm'),
			prepare: () => preparePrompt(remove ? 'remove_sign_in_method' : 'add_sign_in_method', provider)
		});
		if (credential) return credential;
		closed += 1;
		throw new Error('closed');
	}

	/** Runs a call of the card, which words a refusal. A session that ended meanwhile goes to sign-in and back. */
	async function call<T>(run: () => Promise<T>): Promise<T> {
		try {
			return await run();
		} catch (err) {
			if (sessionEnded(err)) location.assign(signinLocation(page.url));
			throw err;
		}
	}

	async function add(provider: string, password: string) {
		const credential = await answer(provider, false);
		location.assign(await call(() => addSignInMethod(provider, password, credential)));
	}

	async function addEmail(email: string) {
		const credential = await answer(EMAIL_METHOD, false, email);
		await call(() => addEmailMethod(email, credential));
	}

	async function remove(provider: string, password: string) {
		const credential = await answer(provider, true, provider === EMAIL_METHOD ? data.methods?.added_email : undefined);
		await call(() => removeSignInMethod(provider, password, credential));
		await reload();
	}
</script>

<svelte:head>
	<title>{t('shell_sign_in_methods')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_sign_in_methods')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('shell_sign_in_methods') })} />{/snippet}
</PageHeader>
{#if data.methods}
	{#key closed}
		<SignInMethodsCard
			class="max-w-prose"
			methods={data.passkey ? { ...data.methods, fresh: true } : data.methods}
			providers={offeredProviders(data.offered)}
			email={data.user?.email}
			passwordHref={data.offered?.email ? '/forgot' : undefined}
			helpHref={data.offered?.email ? '/help/sign-in' : undefined}
			refusal={data.refusal}
			onadd={add}
			onaddemail={data.offered?.email ? addEmail : undefined}
			onremove={remove}
			onsigninagain={async () => location.assign(await switchAccount(fetch, page.url))}
		/>
	{/key}
{:else}
	<ErrorState message={data.message ?? ''} onretry={reload} />
{/if}
