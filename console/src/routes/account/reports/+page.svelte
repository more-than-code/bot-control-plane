<script lang="ts">
	import { Breadcrumbs } from '@more-than-code/product-kit-web/breadcrumb';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { ReportAdditionCard, type ReportAdditionStatus } from '@more-than-code/product-kit-web/report-card';
	import { ReportList, type SentReport } from '@more-than-code/product-kit-web/report-panel';
	import { accountTrail } from '$lib/account-trail';
	import { formatDay } from '$lib/format';
	import { HELP_PAGE, REPORTS_PAGE } from '$lib/help';
	import { t } from '$lib/i18n';
	import { pictureProps, ReportPictures } from '$lib/report-pictures.svelte';
	import { addToReport, deleteReport, reportPages, sendReport } from '$lib/reports';
	import { SUPPORT_EMAIL } from '$lib/site-url';
	import { timeZoneSource } from '$lib/time-zone';
	import { randomUuid } from '$lib/uuid';

	// The reports the person sent (api-v1 v1.115, v1.134; docs/spec-report-additions.md), with small copies of their pictures (v1.136, docs/spec-report-picture-copies.md). The list and the cards are the kit's.
	let { data } = $props();
	const zone = timeZoneSource();

	/** `id` names the note, `newId` the report it becomes once the old one takes no more: each stays the same for every try. */
	let adding = $state.raw<{ report: string; id: string; newId: string; pictures: ReportPictures } | null>(null);
	let addition = $state<ReportAdditionStatus>('draft');
	/** The note goes, or went, as a new report. */
	let asNew = $state(false);

	function startAdding(report: SentReport) {
		adding = { report: String(report.id), id: randomUuid(), newId: randomUuid(), pictures: new ReportPictures() };
		addition = 'draft';
		asNew = false;
	}

	async function add(note: string, reload: () => Promise<void>) {
		const now = adding;
		if (!now) return;
		addition = 'sending';
		const result = await addToReport(now.report, now.id, note, await now.pictures.toSend(!!data.reportPictures));
		if (adding === now) addition = result;
		if (result === 'sent') await reload(); // the list then shows the note; the open report stays open
	}

	async function addAsNew(old: SentReport, note: string, reload: () => Promise<void>) {
		const now = adding;
		if (!now) return;
		addition = 'sending';
		asNew = true;
		// A report needs details; with pictures alone, the old title says what it is about.
		const result = await sendReport(now.newId, { kind: old.kind, title: old.title, details: note || old.title }, REPORTS_PAGE, await now.pictures.toSend(!!data.reportPictures));
		if (adding === now) addition = result;
		if (result === 'sent') await reload();
	}

	let deleting = $state.raw<{ report: SentReport; reload: () => Promise<void> } | null>(null);
	let asking = $state(false);
	let deleteFailed = $state(false);

	function askDelete(report: SentReport, reload: () => Promise<void>) {
		deleting = { report, reload };
		deleteFailed = false;
		asking = true;
	}

	async function remove() {
		if (!deleting) return;
		deleteFailed = !(await deleteReport(String(deleting.report.id)));
		if (deleteFailed) return;
		asking = false;
		await deleting.reload();
	}
</script>

<svelte:head>
	<title>{t('help_mine')} · Deploybot</title>
</svelte:head>

{#snippet before()}<Breadcrumbs items={accountTrail({ label: t('help_title'), href: HELP_PAGE }, { label: t('help_mine') })} />{/snippet}
<PageHeader title={t('help_mine')} {before} />
<ReportList
	class="max-w-prose"
	level={2}
	load={reportPages(fetch)}
	formatDate={(iso) => formatDay(iso, zone?.current)}
	defectLabel={t('help_problem')}
	requirementLabel={t('help_idea')}
	loadingText={t('help_loading')}
	emptyText={t('help_empty')}
	failedText={t('help_load_failed')}
	retryLabel={t('help_retry')}
	olderLabel={t('help_older')}
	pictures={{
		listLabel: t('help_pictures'),
		openLabel: (picture) => t('help_picture_open', { picture: picture.label }),
		goneText: t('help_picture_gone')
	}}
	additions={{
		listLabel: t('help_added'),
		addedLabel: (date) => t('help_added_on', { date }),
		picturesLabel: () => t('help_added_pictures')
	}}
	actions={reportActions}
/>

{#snippet reportActions(report: SentReport, reload: () => Promise<void>)}
	{#if adding?.report === report.id}
		{@const pictures = adding.pictures}
		{#key adding.id}
			<ReportAdditionCard
				title={t('help_add')}
				subject={report.title}
				status={addition}
				noteLabel={t('help_note')}
				hint={t('help_note_hint') + (data.reportPictures ? t('help_hint_copies') : '')}
				sendLabel={t('help_send')}
				sendingLabel={t('help_sending')}
				cancelLabel={t('common_cancel')}
				sentText={asNew ? t('help_sent') : t('help_note_sent')}
				failedText={t('help_failed', { email: SUPPORT_EMAIL })}
				limitedText={asNew ? t('help_limited') : t('help_note_limited')}
				closedText={t('help_note_closed')}
				newReportLabel={t('help_note_new')}
				dictation
				{...pictureProps(pictures)}
				onsend={(note) => void add(note, reload)}
				onnewreport={(note) => void addAsNew(report, note, reload)}
				oncancel={() => (adding = null)}
			/>
		{/key}
		{#if pictures.refused}<Notice tone="error" class="mt-3" text={t('help_picture_refused')} />{/if}
	{/if}
	{#if adding?.report !== report.id || addition === 'sent'}
		<Button variant="outline" size="sm" onclick={() => startAdding(report)}>{t('help_add')}</Button>
		<Button variant="outline" size="sm" onclick={() => askDelete(report, reload)}>{t('help_delete')}</Button>
	{/if}
{/snippet}

<Confirm
	bind:open={asking}
	title={t('help_delete_title', { title: deleting?.report.title ?? '' })}
	message={t('help_delete_message')}
	confirmLabel={t('help_delete')}
	cancelLabel={t('common_cancel')}
	onconfirm={remove}
>
	{#snippet details()}
		{#if deleteFailed}<Notice tone="error" text={t('help_delete_failed')} />{/if}
	{/snippet}
</Confirm>
