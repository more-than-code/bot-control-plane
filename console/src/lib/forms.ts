import { applyAction, deserialize, enhance as kitEnhance } from '$app/forms';
import { invalidateAll } from '$app/navigation';
import { page } from '$app/state';
import type { ActionResult, SubmitFunction } from '@sveltejs/kit';
import { findClientAction } from './client-actions';

export { applyAction, deserialize };

type ClientSend = NonNullable<ReturnType<typeof findClientAction>>;

/**
 * `use:enhance` for the console (spec-console-embedded §4.4). A form whose action has a client action
 * (`$lib/client-actions`) runs it in the browser, which calls `/v1` itself; any other form posts to its server action
 * through SvelteKit's own `enhance`, as before. The submit callback, `update()` and `applyAction` behave like
 * SvelteKit's, so a component keeps its `use:enhance={…}` code and its `form` prop when its page is ported.
 *
 * One press, one request: while a button's request runs, and until its callback is done, another press of that button
 * sends nothing (a double click made two projects). Another button of the form, and a submit from code without a
 * button, still send. A button whose requests may overlap says so with `data-overlap`.
 */
export function enhance(formElement: HTMLFormElement, submit: SubmitFunction = () => undefined) {
	const kit = kitEnhance(formElement, submit);
	const running = new Set<HTMLElement>();

	async function update(action: URL, result: ActionResult, reset = true, shouldInvalidateAll = true): Promise<void> {
		if (result.type === 'success') {
			if (reset) HTMLFormElement.prototype.reset.call(formElement);
			if (shouldInvalidateAll) await invalidateAll();
		}
		// As in SvelteKit: a success or failure belongs to the page only when the action is on this page.
		if (location.origin + location.pathname === action.origin + action.pathname || result.type === 'redirect' || result.type === 'error') {
			await applyAction(result);
		}
	}

	async function onSubmit(event: SubmitEvent): Promise<void> {
		const submitter = event.submitter as HTMLButtonElement | HTMLInputElement | null;
		const raw = submitter?.hasAttribute('formaction') ? submitter.formAction : formElement.action;
		const action = new URL(raw, location.href);
		const run = findClientAction(action, page.data);
		// No client action: SvelteKit's enhance (added first) handles this submit.
		if (!run) return;
		event.preventDefault();
		event.stopImmediatePropagation();
		if (!submitter || submitter.hasAttribute('data-overlap')) return send(action, run, submitter);
		if (running.has(submitter)) return;
		running.add(submitter);
		try {
			await send(action, run, submitter);
		} finally {
			running.delete(submitter);
		}
	}

	async function send(action: URL, run: ClientSend, submitter: HTMLButtonElement | HTMLInputElement | null): Promise<void> {
		const formData = new FormData(formElement, submitter);
		const controller = new AbortController();
		let cancelled = false;
		const callback =
			(await submit({ action, cancel: () => (cancelled = true), controller, formData, formElement, submitter })) ??
			(({ result }: { result: ActionResult }) => update(action, result));
		if (cancelled) return;
		let result: ActionResult;
		try {
			result = await run(formData, controller.signal);
		} catch (error) {
			if (error instanceof Error && error.name === 'AbortError') return;
			result = { type: 'error', error };
		}
		await callback({
			action,
			formData,
			formElement,
			result,
			update: (opts?: { reset?: boolean; invalidateAll?: boolean }) => update(action, result, opts?.reset, opts?.invalidateAll)
		});
	}

	// Capture phase, so this runs before SvelteKit's listener and can take the submit.
	formElement.addEventListener('submit', onSubmit, { capture: true });
	return {
		destroy() {
			formElement.removeEventListener('submit', onSubmit, { capture: true });
			kit.destroy();
		}
	};
}

/**
 * A component's own action post (`fetch(url, {x-sveltekit-action})` then `deserialize`): the client action when the
 * URL has one, else the server action.
 */
export async function postAction(url: string, formData: FormData, signal?: AbortSignal): Promise<ActionResult> {
	const action = new URL(url, location.href);
	const run = findClientAction(action, page.data);
	if (run) return run(formData, signal);
	const response = await fetch(action, {
		method: 'POST',
		headers: { accept: 'application/json', 'x-sveltekit-action': 'true' },
		body: formData,
		cache: 'no-store',
		signal
	});
	return deserialize(await response.text());
}
