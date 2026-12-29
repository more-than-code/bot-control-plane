<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Switch } from '@more-than-code/product-kit-web/switch';
	import { accountTrail } from '$lib/account-trail';
	import MessageText from '$lib/components/MessageText.svelte';
	import { apiCall, failureMessage } from '$lib/api';
	import { t } from '$lib/i18n';
	import { parseProblemEmails } from '$lib/shape';

	// Account, Email notifications (api-v1 v1.95, docs/spec-host-problem-emails.md). The emails link here. The switch
	// comes with the session (`GET /v1/me`, the layout load), so the page has no load of its own.
	let { data } = $props();

	// The tap shows at once; a failed save puts the switch back.
	let on = $derived(data.problemEmails?.on ?? false);
	let busy = $state(false);
	let error = $state('');
	let note = $state('');

	async function change(next: boolean) {
		if (busy) return;
		const before = on;
		on = next;
		busy = true;
		error = note = '';
		try {
			const saved = parseProblemEmails(await apiCall(fetch, '/v1/me/problem-emails', { method: 'PUT', body: { on: next } }));
			on = saved?.on ?? next;
			note = t(on ? 'mailpage_on' : 'mailpage_off');
			await invalidateAll();
		} catch (err) {
			on = before;
			error = failureMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head>
	<title>{t('shell_emails')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('shell_emails')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('shell_emails') })} />{/snippet}
</PageHeader>
<div class="grid gap-4">
	{#if error}
		<Notice tone="error"><MessageText text={error} /></Notice>
	{/if}
	{#if data.problemEmails?.available}
		<p class="text-muted-foreground max-w-prose text-sm break-words">{t('mailpage_address', { email: data.user?.email ?? '' })}</p>
		<Card.Root class="max-w-prose">
			<Card.Content>
				<div class="flex min-h-11 items-center justify-between gap-4">
					<div class="grid min-w-0 gap-1">
						<Label for="problem-emails">{t('mailpage_hosts')}</Label>
						<p id="problem-emails-help" class="text-muted-foreground text-sm">{t('mailpage_hosts_help')}</p>
					</div>
					<Switch id="problem-emails" aria-describedby="problem-emails-help" bind:checked={() => on, (next) => void change(next)} />
				</div>
			</Card.Content>
		</Card.Root>
	{:else}
		<Notice tone="info">{t('mailpage_unavailable')}</Notice>
	{/if}
	<p class={note ? 'text-sm' : 'sr-only'} role="status" aria-live="polite">{note}</p>
</div>
