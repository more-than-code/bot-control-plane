<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { apiCall, failureMessage } from '$lib/api';
	import type { Project } from '$lib/api-types';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { t, textParts } from '$lib/i18n';
	import { toastLocked } from '$lib/success-toast';

	/** While an unlock is open (api-v1 v1.103): who may change the project until when. Lock now only closes, so it asks for nothing. */
	let { project, canLock }: { project: Project; canLock: boolean } = $props();

	const unlock = $derived(project.unlock ?? null);
	let now = $state(Date.now());
	$effect(() => {
		if (!unlock) return;
		now = Date.now();
		// Capped: a longer wait than setTimeout takes would fire at once.
		const timer = setTimeout(() => (now = Date.now()), Math.min(86_400_000, Math.max(0, Date.parse(unlock.until) - now) + 500));
		return () => clearTimeout(timer);
	});
	const open = $derived(unlock != null && Date.parse(unlock.until) > now);

	let busy = $state(false);
	let error = $state('');

	async function lock() {
		busy = true;
		error = '';
		try {
			await apiCall(fetch, `/v1/projects/${project.id}/unlock`, { method: 'DELETE' });
			toastLocked();
			await invalidateAll();
		} catch (err) {
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

{#if unlock && open}
	<div class="mb-4 grid gap-2" data-unlock>
		<Notice tone="warning">
			<div class="flex flex-wrap items-center gap-x-3 gap-y-2">
				<span class="min-w-0 break-words"
					>{#each textParts('prot_unlocked', { client: unlock.client_name || t('prot_an_agent') }) as part, index (index)}{#if part.name === 'time'}<LocalTime iso={unlock.until} />{:else}{part.text}{/if}{/each}</span
				>
				{#if canLock}<Button type="button" size="sm" variant="outline" class="max-sm:min-h-11" disabled={busy} onclick={lock}>{t('prot_lock_now')}</Button>{/if}
			</div>
		</Notice>
		{#if error}<Notice tone="error"><MessageText text={error} /></Notice>{/if}
	</div>
{/if}
