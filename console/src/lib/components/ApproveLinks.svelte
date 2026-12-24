<script lang="ts">
	import { page } from '$app/state';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { redirectTo } from '$lib/action-result';
	import { accountName, type Me } from '$lib/approval-who';
	import { applyAction } from '$lib/forms';
	import { t } from '$lib/i18n';
	import { switchAccount } from '$lib/switch-account';

	/**
	 * The links under an approve page, in every state of it: back into the console, and out of the wrong account. The kit
	 * has no account link yet; this one goes when it ships (Product Kit DEF-20261224-approve-pages-a-sign-out-and-use-another-1bax).
	 */
	let { user, home = true }: { user: Me['user']; /** Off where the page has its own way back. */ home?: boolean } = $props();

	let busy = $state(false);
	let failed = $state(false);

	async function leave() {
		busy = true;
		failed = false;
		try {
			await applyAction(redirectTo(await switchAccount(fetch, page.url)));
		} catch {
			failed = true;
		}
		busy = false;
	}
</script>

<div class="mt-6 grid gap-2 text-sm" data-approve-links>
	{#if failed}<Notice tone="error">{t('switch_failed')}</Notice>{/if}
	<div class="text-muted-foreground flex flex-wrap items-center gap-x-6 gap-y-1">
		{#if home}<a class="hover:text-foreground inline-flex min-h-11 items-center underline underline-offset-3" href="/projects">{t('back_to_projects')}</a>{/if}
		{#if user}
			<p class="flex min-w-0 flex-wrap items-center gap-x-1.5">
				<span class="min-w-0 wrap-anywhere">{t('switch_not_you', { account: accountName(user) })}</span>
				<Button variant="link" class="text-muted-foreground hover:text-foreground h-11 px-0 font-normal underline underline-offset-3" disabled={busy} onclick={leave}>{t('switch_account')}</Button>
			</p>
		{/if}
	</div>
</div>
