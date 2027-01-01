<script lang="ts">
	import { ApprovalEffects, SaveCard, type SaveTarget } from '@more-than-code/product-kit-web/approval';
	import { PageBody } from '@more-than-code/product-kit-web/page-body';
	import { actImpact, logLimitEffects } from '$lib/approval-pages';
	import { logLimitWho } from '$lib/approval-who';
	import ApproveLinks from '$lib/components/ApproveLinks.svelte';
	import SaveLinkClosed from '$lib/components/SaveLinkClosed.svelte';
	import { t } from '$lib/i18n';
	import { logLimitChanges, logLimitSettings, logLimitTarget, logLimitTitle, placeName, saveLogLimit, type LogLimitPlace } from '$lib/save-log-limit';
	import { browserTimeZone, timeZoneSource } from '$lib/time-zone';

	let { data } = $props();

	const zones = timeZoneSource();
	const zone = $derived(zones?.current ?? browserTimeZone() ?? 'UTC');
	let busy = $state(false);
	// What the saves found, kept until another link is opened.
	let places = $derived<LogLimitPlace[]>(data.view === 'open' ? data.places : []);
	let went = $derived<Record<string, Pick<SaveTarget, 'state' | 'reason'>>>(data.view === 'open' ? {} : {});

	const open = $derived(places.filter((place) => place.may === 'save'));
	const targets = $derived(data.view === 'open' ? places.map((place) => ({ ...logLimitTarget(data.link, place, zone), ...went[place.id] })) : []);
	const who = $derived(
		logLimitWho(
			data,
			(open.length > 0 ? open : places).map((place) => ({ id: place.id, name: placeName(place) }))
		)
	);

	async function save(keys: string[]) {
		if (data.view !== 'open' || busy) return;
		const { link } = data;
		busy = true;
		for (const key of keys) {
			const place = places.find((item) => item.id === key);
			if (!place) continue;
			went = { ...went, [key]: { state: 'saving' } };
			const { saved, ...outcome } = await saveLogLimit(fetch, link, place, zone);
			if (outcome.state === 'changed' || outcome.state === 'same') places = places.map((item) => (item.id === key ? { ...item, saved } : item));
			went = { ...went, [key]: outcome };
		}
		busy = false;
	}
</script>

<svelte:head>
	<title>{t('save_page_log')} · Deploybot</title>
</svelte:head>

<PageBody>
	{#if data.view === 'open'}
		{@const { link } = data}
		<SaveCard
			title={logLimitTitle(link, places)}
			{who}
			impact={actImpact(link.days === null ? 'logsoff' : 'logs')}
			changes={logLimitChanges(link, places, zone)}
			{targets}
			hint={open.some((place) => place.protected) ? t('save_passkey') : undefined}
			settings={places.length === 1 && open.length === 1 ? { href: logLimitSettings(link, places[0]), label: t('save_log_settings') } : undefined}
			{busy}
			onsave={save}
		>
			<ApprovalEffects effects={logLimitEffects(link.days, targets.filter(({ state }) => state !== 'same' && state !== 'refused').length)} />
		</SaveCard>
	{:else}
		<SaveLinkClosed title={t('save_page_log')} view={data.view} message={data.message} missing={t('save_no_project')} />
	{/if}
	<ApproveLinks user={data.user} />
</PageBody>
