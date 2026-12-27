<script lang="ts">
	import { onMount } from 'svelte';
	import { Confirm } from '@more-than-code/product-kit-web/confirm';
	import PasskeyNote from '$lib/components/PasskeyNote.svelte';
	import { t } from '$lib/i18n';
	import type { CredentialJson } from '$lib/passkey';
	import { sentences } from '$lib/approval-effects';
	import { provideGate, type OneStep } from '$lib/passkey-gate';
	import { PasskeyPrompt, PasskeyStep } from '$lib/passkey-step.svelte';

	/** The one passkey dialog of the console, in the root layout (`$lib/passkey-gate`). */
	type Question =
		| { kind: 'check'; cause: string | null; step: PasskeyStep; answer: (ok: boolean) => void }
		| { kind: 'step'; ask: OneStep; step: PasskeyPrompt; answer: (credential: CredentialJson | null) => void };

	let question = $state.raw<Question | null>(null);
	let open = $state(false);

	/** Closing without an answer is a no. Cancel, Escape and a newer question all end here. */
	function drop() {
		if (question?.kind === 'check') question.answer(false);
		else question?.answer(null);
		open = false;
	}

	function show(next: Question) {
		drop();
		question = next;
		open = true;
	}

	onMount(() => {
		const leave = provideGate({
			check: (cause) =>
				new Promise((answer) => {
					const step = new PasskeyStep();
					show({ kind: 'check', cause, step, answer });
					// The API has just refused, so a check it still listed has run out.
					void step.start().then(() => step.need === 'none' && step.again());
				}),
			step: (ask) =>
				new Promise((answer) => {
					const step = new PasskeyPrompt(ask.prepare);
					show({ kind: 'step', ask, step, answer });
					void step.start();
				})
		});
		return () => {
			drop();
			leave();
		};
	});

	/** From the tap. A dialog closed while the browser prompt was open has already answered no. */
	async function confirm() {
		const now = question;
		if (now?.kind === 'check') {
			if (!(await now.step.pass())) return;
			now.answer(true);
		} else if (now?.kind === 'step') {
			const credential = await now.step.ask();
			if (!credential) return;
			now.answer(credential);
		}
		if (question === now) open = false;
	}

	/** A first passkey also counts as the check; a step still asks for it. */
	function added(now: Question) {
		if (now.kind !== 'check') return;
		now.answer(true);
		if (question === now) open = false;
	}
</script>

{#if question}
	{@const now = question}
	<Confirm
		bind:open
		title={now.kind === 'step' ? now.ask.title : t('pkgate_title')}
		message={now.kind === 'step' ? now.ask.message : sentences([now.cause ?? '', t('pkgate_message')].filter(Boolean))}
		confirmLabel={now.kind === 'step' ? now.ask.confirmLabel : t('passkey_confirm')}
		cancelLabel={t('common_cancel')}
		destructive={now.kind === 'step' && now.ask.destructive === true}
		confirmDisabled={!now.step.ready}
		onconfirm={confirm}
		oncancel={drop}
	>
		{#snippet details()}
			<PasskeyNote step={now.step} needs={t('pkgate_needs')} onAdded={() => added(now)} />
		{/snippet}
	</Confirm>
{/if}
