import type { CredentialJson, Prepared } from './passkey';

/**
 * The passkey question any page may need (docs/spec-protected-projects.md): `PasskeyGate` in the root layout shows it,
 * and the code that needs an answer asks here. Before the layout is on the page there is nobody to ask, so the answer
 * is no.
 */
export type OneStep = {
	title: string;
	message: string;
	confirmLabel: string;
	destructive?: boolean;
	/** Starts the prompt of this step. */
	prepare: () => Promise<Prepared<PublicKeyCredentialRequestOptions>>;
};

export type Gate = {
	/** The check that lasts 5 minutes: true once the API accepted it. */
	check(): Promise<boolean>;
	/** A step that asks each time: the answer to send with it, or null when the person cancelled. */
	step(ask: OneStep): Promise<CredentialJson | null>;
};

let gate: Gate | null = null;
let checking: Promise<boolean> | null = null;

/** The layout's gate; returns how to take it away. */
export function provideGate(next: Gate): () => void {
	gate = next;
	return () => {
		if (gate === next) gate = null;
	};
}

/** Calls that are refused together share one question. */
export function stepUp(): Promise<boolean> {
	if (!gate) return Promise.resolve(false);
	checking ??= gate.check().finally(() => (checking = null));
	return checking;
}

export function confirmStep(ask: OneStep): Promise<CredentialJson | null> {
	return gate ? gate.step(ask) : Promise.resolve(null);
}
