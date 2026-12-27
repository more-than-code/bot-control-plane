import { beforeNavigate } from '$app/navigation';

/** The part of SvelteKit's `BeforeNavigate` this needs. */
type Leaving = { to: { url: URL } | null; willUnload: boolean; complete: Promise<void> };

/**
 * Where a tap is taking the page while its data loads. SvelteKit drops a running navigation when anything
 * invalidates (`navigate` compares its token), so a timed or button re-read asks this first. `navigating` from
 * `$app/state` is no use here: after a dropped navigation it stays set.
 */
export class PendingNavigation {
	#to = $state.raw<URL | null>(null);

	get to(): URL | null {
		return this.#to;
	}

	start(navigation: Leaving): void {
		if (navigation.willUnload || !navigation.to) return;
		const url = navigation.to.url;
		this.#to = url;
		// A newer tap has replaced `#to` by the time the older one settles.
		const settled = () => {
			if (this.#to === url) this.#to = null;
		};
		navigation.complete.then(settled, settled);
	}
}

/** Call while a component initializes, like `beforeNavigate`. */
export function pendingNavigation(): PendingNavigation {
	const pending = new PendingNavigation();
	beforeNavigate((navigation) => pending.start(navigation));
	return pending;
}
