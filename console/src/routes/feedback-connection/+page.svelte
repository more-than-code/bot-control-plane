<script lang="ts">
	import { invalidate, invalidateAll } from '$app/navigation';
	import { untrack } from 'svelte';
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Button } from '@more-than-code/product-kit-web/button';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { ConnectionPanel } from '@more-than-code/product-kit-web/connection';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { ErrorState } from '@more-than-code/product-kit-web/state';
	import { accountTrail } from '$lib/account-trail';
	import MessageText from '$lib/components/MessageText.svelte';
	import { failureMessage } from '$lib/api';
	import { endConnection, findReports, startConnection, type FoundReport } from '$lib/feedback-connection';
	import { formatDay } from '$lib/format';
	import { messageText, t } from '$lib/i18n';
	import { DEFECT_DRAINER_URL } from '$lib/site-url';
	import { preparePrompt, type CredentialJson } from '$lib/passkey';
	import { confirmStep } from '$lib/passkey-gate';
	import { timeZoneSource } from '$lib/time-zone';

	// Where reports about Deploybot go (docs/spec-support-agent.md), and who sent one. Only for the server's owner.
	let { data } = $props();

	const zone = timeZoneSource();
	const day = (iso: string) => formatDay(iso, zone?.current);

	/** What went wrong on the way back from Defect Drainer. `connected` needs no word: the panel shows it. */
	function resultText(result: string | null): string {
		if (result === 'denied') return t('fbconn_denied');
		if (result === 'expired') return t('fbconn_expired');
		return result === 'failed' ? t('fbconn_failed') : '';
	}

	let error = $state(untrack(() => resultText(data.result)));
	let note = $state('');
	let busy = $state(false);

	/** Runs a step with the answer to its own passkey prompt; closing the prompt changes nothing. */
	async function withPasskey(action: 'connect_feedback' | 'disconnect_feedback', run: (credential: CredentialJson) => Promise<void>) {
		if (busy) return;
		busy = true;
		error = note = '';
		try {
			const credential = await confirmStep({
				title: t(action === 'connect_feedback' ? 'fbconn_connect_title' : 'fbconn_disconnect_title'),
				message: t('pkgate_message_once'),
				confirmLabel: t('passkey_confirm'),
				prepare: () => preparePrompt(action)
			});
			if (credential) await run(credential);
		} catch (err) {
			error = messageText(failureMessage(err));
		} finally {
			busy = false;
		}
	}

	const connect = () => withPasskey('connect_feedback', async (credential) => location.assign(await startConnection(credential)));
	const disconnect = () =>
		withPasskey('disconnect_feedback', async (credential) => {
			if (!(await endConnection(credential))) note = t('fbconn_not_revoked');
			await invalidateAll();
		});

	const details = $derived([
		...(data.connection?.project ? [{ label: t('fbconn_project'), value: data.connection.project }] : []),
		...(data.connection?.connectedAt ? [{ label: t('fbconn_since'), value: day(data.connection.connectedAt) }] : [])
	]);

	let code = $state('');
	let searching = $state(false);
	let found = $state.raw<FoundReport[] | null>(null);
	let findError = $state('');

	async function find(event: SubmitEvent) {
		event.preventDefault();
		if (searching || code.trim() === '') return;
		searching = true;
		found = null;
		findError = '';
		try {
			found = await findReports(code);
		} catch (err) {
			findError = failureMessage(err);
		} finally {
			searching = false;
		}
	}
</script>

<svelte:head>
	<title>{t('fbconn_title')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('fbconn_title')} subtitle={t('fbconn_about')}>
	{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('fbconn_title') })} />{/snippet}
</PageHeader>
{#if !data.connection}
	<ErrorState message={messageText(data.message ?? '')} onretry={() => invalidate('app:feedback-connection')} />
{:else if data.connection.status === 'off'}
	<Notice tone="info" text={t('fbconn_off')} />
{:else}
	{@const status = data.connection.status}
	<div class="grid max-w-prose gap-6">
		<ConnectionPanel
			title="Defect Drainer"
			description={t('fbconn_what')}
			{status}
			statusText={t(status === 'connected' ? 'fbconn_connected' : status === 'ended' ? 'fbconn_ended' : 'fbconn_disconnected')}
			note={note || (status === 'ended' ? t('fbconn_ended_note') : undefined)}
			{details}
			{error}
			{busy}
			connectLabel={t(status === 'ended' ? 'fbconn_again' : 'fbconn_connect')}
			disconnectLabel={t('fbconn_disconnect')}
			disconnectTitle={t('fbconn_disconnect_title')}
			disconnectMessage={t('fbconn_disconnect_message')}
			disconnectConfirmLabel={t('fbconn_disconnect')}
			cancelLabel={t('common_cancel')}
			onconnect={() => void connect()}
			ondisconnect={() => void disconnect()}
		/>
		{#if status !== 'disconnected'}
			<p class="text-sm">
				<a class="underline underline-offset-4 max-sm:inline-flex max-sm:min-h-11 max-sm:items-center" href={DEFECT_DRAINER_URL} rel="noopener noreferrer" target="_blank">{t('fbconn_open')}<span class="sr-only">{` ${t('tag_new_tab')}`}</span></a>
			</p>
		{/if}
		<Card.Root>
			<Card.Content class="grid gap-4">
				<form class="grid gap-2" onsubmit={find}>
					<Label for="report-code">{t('fbconn_find')}</Label>
					<div class="flex flex-wrap gap-2">
						<Input id="report-code" class="w-40 font-mono uppercase max-sm:h-11" maxlength={20} placeholder="7K4Q-M2XD" autocomplete="off" autocapitalize="characters" spellcheck={false} aria-describedby="report-code-help" bind:value={code} />
						<Button type="submit" variant="outline" disabled={searching || code.trim() === ''} aria-busy={searching}>{t('fbconn_find_button')}</Button>
					</div>
					<p id="report-code-help" class="text-muted-foreground text-sm">{t('fbconn_find_help')}</p>
				</form>
				{#if findError}<Notice tone="error"><MessageText text={findError} /></Notice>{/if}
				<div class="grid gap-4" role="status">
					{#if found?.length === 0}<p class="text-sm">{t('fbconn_find_none')}</p>{/if}
					{#each found ?? [] as report (report.id)}
						<div class="grid gap-1 border-t pt-4 text-sm">
							<p class="text-muted-foreground text-xs">{t(report.kind === 'requirement' ? 'help_idea' : 'help_problem')} · {day(report.createdAt)}</p>
							<p class="wrap-anywhere">{report.name} · <a class="underline underline-offset-4" href="mailto:{encodeURIComponent(report.email)}">{report.email}</a></p>
							{#if report.deleted}
								<p class="text-muted-foreground">{t('fbconn_deleted')}</p>
							{:else}
								<p class="font-medium wrap-anywhere">{report.title}</p>
								<p class="text-muted-foreground wrap-anywhere whitespace-pre-wrap">{report.details}</p>
							{/if}
						</div>
					{/each}
				</div>
			</Card.Content>
		</Card.Root>
	</div>
{/if}
