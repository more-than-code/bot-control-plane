<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { page } from '$app/state';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Skeleton } from '@more-than-code/product-kit-web/skeleton';
	import { ErrorState } from '@more-than-code/product-kit-web/state';
	import { kindIcon } from '$lib/activity-icons';
	import { ApiError, apiCall, failureMessage, isSignedOut } from '$lib/api';
	import { formatUtcDay } from '$lib/format';
	import { t } from '$lib/i18n';
	import { signinLocation } from '$lib/safe-next';
	import { parseOwnActivity } from '$lib/shape';
	import { ownDidText, viaText, type OwnActivityDay } from '$lib/user-activity';

	// What the person did in the last 30 days (api-v1 v1.123, docs/spec-profile-page.md). It loads after the page, so
	// that a slow or failed answer leaves the profile usable. `initial` is for tests, which don't run `onMount`.
	let { initial = null }: { initial?: OwnActivityDay[] | null } = $props();

	/** How many days show before "Show all". */
	const DAYS = 7;

	// svelte-ignore state_referenced_locally
	let days = $state.raw(initial);
	let error = $state('');
	let all = $state(false);
	let list = $state<HTMLElement>();
	const shown = $derived(all ? (days ?? []) : (days ?? []).slice(0, DAYS));

	async function load() {
		try {
			const answer = parseOwnActivity(await apiCall(fetch, '/v1/me/activity'));
			if (!answer) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
			days = answer;
			error = '';
		} catch (err) {
			if (isSignedOut(err)) location.assign(signinLocation(page.url));
			else error = failureMessage(err);
		}
	}
	onMount(() => void load());

	// The button goes, so focus moves on to the first day it brought in.
	async function showAll() {
		all = true;
		await tick();
		(list?.children[DAYS] as HTMLElement | undefined)?.focus();
	}
</script>

<section class="max-w-prose min-w-0" aria-busy={!days && !error}>
	<PageHeader level={2} title={t('ownact_title')} />
	<p class="text-muted-foreground mb-3 text-sm">{t('ownact_about')}</p>
	{#if error}
		<ErrorState message={error} onretry={load} />
	{:else if !days}
		<div class="border-border grid gap-3 rounded-lg border px-4 py-3">
			<span class="sr-only">{t('ownact_loading')}</span>
			<Skeleton class="h-4 w-24" />
			<Skeleton class="h-4 w-full" />
			<Skeleton class="h-4 w-3/4" />
		</div>
	{:else if days.length === 0}
		<p class="text-muted-foreground text-sm">{t('uact_no_days')}</p>
	{:else}
		<div class="border-border divide-border divide-y rounded-lg border">
			<div bind:this={list} class="divide-border divide-y">
				{#each shown as { day, events } (day)}
					<div tabindex="-1" class="grid gap-2 px-4 py-3 outline-none">
						<h3 class="text-muted-foreground text-xs font-medium">{formatUtcDay(day)}</h3>
						<ul class="grid gap-2">
							{#each events as event, n (n)}
								{@const Icon = kindIcon(event.kind)}
								{@const via = viaText(event.via, true)}
								<li class="flex gap-2.5 text-sm">
									<Icon class="text-muted-foreground mt-0.5 size-4 shrink-0" aria-hidden="true" />
									<p class="min-w-0 wrap-anywhere">
										{ownDidText(event)}<span class="text-muted-foreground"
											>{#if event.project}{' · '}<a class="hover:text-foreground underline underline-offset-4 max-sm:py-2" href="/projects/{event.project.id}">{event.project.name}</a>{/if}{#if via}{' · '}{via}{/if}</span
										>
									</p>
								</li>
							{/each}
						</ul>
					</div>
				{/each}
			</div>
			{#if shown.length < days.length}
				<Button variant="ghost" class="min-h-11 w-full rounded-none focus-visible:ring-inset" onclick={showAll}>{t('ownact_show_all')}</Button>
			{/if}
		</div>
	{/if}
</section>
