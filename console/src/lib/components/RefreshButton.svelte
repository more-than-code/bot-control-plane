<script lang="ts">
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import { invalidateAll } from '$app/navigation';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { t } from '$lib/i18n';
	import { singleRefresh } from '$lib/page-refresh';
	import { pendingNavigation } from '$lib/pending-navigation.svelte';

	/** Re-reads the page's data in place; open forms and dialogs keep what was typed. */
	let pending = $state(false);
	const navigation = pendingNavigation();
	// A tapped tab or range that is still loading brings fresh data; a refresh now would drop the tap.
	const refresh = singleRefresh(async () => navigation.to ? undefined : invalidateAll(), (value) => (pending = value));
</script>

<Button variant="outline" onclick={refresh} disabled={pending} aria-busy={pending}>
	<RefreshCw class={pending ? 'size-4 animate-spin' : 'size-4'} />
	{pending ? t('common_refreshing') : t('common_refresh')}
</Button>
