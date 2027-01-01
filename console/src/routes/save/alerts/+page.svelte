<script lang="ts">
	import { ApprovalEffects, SaveCard, type SaveTarget } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { actImpact, alertEffects } from '$lib/approval-pages';
	import { alertsWho } from '$lib/approval-who';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import SaveLinkClosed from '$lib/components/SaveLinkClosed.svelte';
	import { t } from '$lib/i18n';
	import { alertsChanges, alertsSettings, alertsTarget, alertsTitle, saveAlertsLink, type AlertsPlace } from '$lib/save-alerts';

	let { data } = $props();

	let busy = $state(false);
	// What the save found, kept until another link is opened.
	let place = $derived<AlertsPlace | null>(data.view === 'open' ? data.place : null);
	let went = $derived<Partial<Pick<SaveTarget, 'state' | 'reason'>>>(data.view === 'open' ? {} : {});

	async function save() {
		if (data.view !== 'open' || !place || busy) return;
		busy = true;
		went = { state: 'saving' };
		const { saved, ...outcome } = await saveAlertsLink(fetch, data.link, place);
		if (outcome.state === 'changed' || outcome.state === 'same') place = { ...place, saved };
		went = outcome;
		busy = false;
	}
</script>

<svelte:head>
	<title>{t('save_page_alerts')} · Deploybot</title>
</svelte:head>

<PageBody>
	{#if data.view === 'open' && place}
		{@const off = data.link.values.alerts_enabled === false}
		<SaveCard
			title={alertsTitle(data.link, place)}
			who={alertsWho(data, data.org, place.name)}
			impact={actImpact(off ? 'alertsoff' : 'alerts')}
			changes={alertsChanges(data.link, place)}
			targets={[{ ...alertsTarget(data.link, place), ...went }]}
			hint={place.may === 'save' ? t('save_passkey_host') : undefined}
			settings={place.may === 'save' ? { href: alertsSettings(data.link), label: t('save_alerts_settings') } : undefined}
			{busy}
			onsave={save}
		>
			<ApprovalEffects effects={alertEffects(off)} />
		</SaveCard>
	{:else if data.view !== 'open'}
		<SaveLinkClosed title={t('save_page_alerts')} view={data.view} message={data.message} missing={t('save_no_host')} />
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
