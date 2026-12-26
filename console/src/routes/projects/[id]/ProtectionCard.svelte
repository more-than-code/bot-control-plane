<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import * as Card from '@more-than-code/product-kit-web/card';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import { Label } from '@more-than-code/product-kit-web/label';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Switch } from '@more-than-code/product-kit-web/switch';
	import { apiCall, failureMessage } from '$lib/api';
	import type { Changer, Project } from '$lib/api-types';
	import MessageText from '$lib/components/MessageText.svelte';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { t } from '$lib/i18n';
	import { preparedFrom } from '$lib/passkey';
	import { PasskeyPrompt } from '$lib/passkey-step.svelte';
	import { changerRole, parseRevokes, revokeLines, type Revokes } from '$lib/protection';
	import { toastProtection } from '$lib/success-toast';

	/** Settings, "Protection" (api-v1 v1.103): the switch, which asks for the passkey each time, and who can change the project. */
	let {
		project,
		canProtect,
		userId = null,
		changers = null
	}: {
		project: Project;
		/** The project's owner, or its organization's. */
		canProtect: boolean;
		userId?: string | null;
		/** Null when the list could not be read, or is not this person's to see. */
		changers?: Changer[] | null;
	} = $props();

	const on = $derived(project.protected === true);
	const path = $derived(`/v1/projects/${project.id}/protection`);
	const without = $derived((changers ?? []).filter((person) => !person.has_passkey && person.user_id !== userId).length);

	/** One opening of the dialog; `turnOn` stays as it was asked while the answer changes the page behind it. */
	type Ask = { turnOn: boolean; prompt: PasskeyPrompt };
	let ask = $state.raw<Ask | null>(null);
	let open = $state(false);
	let revokes = $state.raw<Revokes | null>(null);
	let sending = $state(false);
	let error = $state('');

	function start() {
		const turnOn = !on;
		revokes = null;
		error = '';
		const prompt = new PasskeyPrompt(async () => {
			try {
				const payload = await apiCall(fetch, `${path}/challenge`, { method: 'POST', body: { protected: turnOn } });
				if (turnOn) revokes = parseRevokes(payload);
				return preparedFrom(payload);
			} catch (err) {
				error = failureMessage(err);
				throw err;
			}
		});
		ask = { turnOn, prompt };
		open = true;
		void prompt.start();
	}

	/** From the tap. A dialog closed while the browser prompt was open changes nothing. */
	async function change() {
		const now = ask;
		if (!now) return;
		error = '';
		const credential = await now.prompt.ask();
		if (!credential || !open || ask !== now) return;
		sending = true;
		try {
			await apiCall(fetch, path, { method: 'PUT', body: { protected: now.turnOn, credential } });
			open = false;
			toastProtection(now.turnOn);
			await invalidateAll();
		} catch (err) {
			error = failureMessage(err);
			void now.prompt.start();
		} finally {
			sending = false;
		}
	}
</script>

<Card.Root id="protection" class="mb-4">
	<Card.Header>
		<Card.Title>{t('prot_title')}</Card.Title>
		<Card.Description>{t('prot_about')}</Card.Description>
	</Card.Header>
	<Card.Content class="grid gap-4">
		<div class="grid gap-1">
			<Label class="flex min-h-11 items-center gap-3">
				<Switch bind:checked={() => on, start} disabled={!canProtect} />
				{t('prot_switch')}
			</Label>
			{#if !canProtect}<p class="text-muted-foreground text-sm">{t('prot_owner_only')}</p>{/if}
		</div>
		{#if canProtect}
			<section class="grid gap-2" aria-labelledby="protection-people">
				<h3 id="protection-people" class="text-sm font-medium">{t('prot_people')}</h3>
				{#if changers}
					<ul class="grid" data-changers>
						{#each changers as person (person.user_id)}
							<li class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 border-b py-2 text-sm last:border-b-0">
								<span class="min-w-0 wrap-anywhere">{person.email}</span>
								<span class="text-muted-foreground">{changerRole(person)}</span>
								{#if !person.has_passkey}<Badge variant="outline">{t('prot_no_passkey')}</Badge>{/if}
							</li>
						{/each}
					</ul>
					{#if changers.some((person) => !person.has_passkey)}<p class="text-muted-foreground text-sm">{t('prot_people_help')}</p>{/if}
				{:else}
					<p class="text-muted-foreground text-sm">{t('prot_people_failed')}</p>
				{/if}
			</section>
		{/if}
	</Card.Content>
</Card.Root>

{#if ask}
	{@const now = ask}
	<Confirm
		bind:open
		title={t(now.turnOn ? 'prot_on_title' : 'prot_off_title', { name: project.name })}
		message={t(now.turnOn ? 'prot_on_message' : 'prot_off_message')}
		confirmLabel={t(now.turnOn ? 'prot_on_confirm' : 'prot_off_confirm')}
		cancelLabel={t('common_cancel')}
		destructive={!now.turnOn}
		confirmDisabled={!now.prompt.ready || (now.turnOn && revokes == null)}
		busy={sending}
		onconfirm={change}
	>
		{#snippet details()}
			{#if now.turnOn}
				{@const lines = revokes ? revokeLines(revokes) : []}
				{#if lines.length > 0}
					<div class="grid gap-1 text-left text-sm">
						<p>{t('prot_revokes')}</p>
						<ul class="list-disc pl-5">
							{#each lines as text (text)}<li>{text}</li>{/each}
						</ul>
					</div>
				{/if}
				{#if without > 0}<p class="text-left text-sm">{t('prot_without', { count: without })}</p>{/if}
				{#if now.prompt.passkeys === 1}
					<Notice tone="warning">{t('prot_second')} <a class="underline underline-offset-3" href="/account/passkeys">{t('prot_passkeys')}</a></Notice>
				{/if}
			{/if}
			{#if error}<Notice tone="error"><MessageText text={error} /></Notice>{/if}
			<PasskeyNote step={now.prompt} busy={sending} asks={t('bstore_asks_passkey')} needs={t('prot_needs')} />
		{/snippet}
	</Confirm>
{/if}
