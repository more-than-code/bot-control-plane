<script lang="ts">
	import { t } from '$lib/i18n';
	import { leavingProjects, type Leaving } from '$lib/leaving-projects';

	/** What removing someone from the organization ends, by project name; read when the dialog opens. */
	let {
		orgId,
		userId,
		self,
		owner
	}: {
		orgId: string;
		userId: string;
		/** The person is leaving by themselves. */
		self: boolean;
		/** The organization's owner, who gets the projects the person owns. */
		owner: string;
	} = $props();

	let leaving = $state.raw<Leaving | null>(null);
	$effect(() => {
		const stop = new AbortController();
		void leavingProjects(fetch, orgId, userId, stop.signal).then((found) => {
			if (!stop.signal.aborted) leaving = found;
		});
		return () => stop.abort();
	});
	const names = (projects: string[]) => projects.join(t('common_list_separator'));
</script>

<div class="grid gap-2 text-sm break-words" aria-live="polite" data-leaving-projects>
	{#if leaving == null}
		<p class="text-muted-foreground">{t('leaving_reading')}</p>
	{:else}
		{#if leaving.loses.length > 0}<p>{t(self ? 'leaving_you_lose' : 'leaving_loses', { projects: names(leaving.loses) })}</p>{/if}
		{#if leaving.passes.length > 0}<p class="font-medium">{t('leaving_passes', { projects: names(leaving.passes), owner })}</p>{/if}
		{#if !leaving.whole}
			<p>{t('leaving_unread')}</p>
		{:else if leaving.loses.length + leaving.passes.length === 0}
			<p>{t('leaving_none')}</p>
		{/if}
	{/if}
</div>
