import Play from '@lucide/svelte/icons/play';
import RotateCw from '@lucide/svelte/icons/rotate-cw';
import ScrollText from '@lucide/svelte/icons/scroll-text';
import Square from '@lucide/svelte/icons/square';
import { t } from '$lib/i18n';
import type { CatalogRunKind, CatalogRunState } from '$lib/project-action';

/** Button and form label for each catalog action on a copy row. `run` is shown as Start. */
export function runLabel(kind: CatalogRunKind): string {
	return t(`run_${kind}`);
}

export const RUN_ICON = { run: Play, stop: Square, restart: RotateCw, logs: ScrollText } as const;

/** Named form action in `+page.server.ts`. */
export const RUN_FORM_ACTION: Record<CatalogRunKind, string> = {
	run: 'catalogRun',
	stop: 'catalogStop',
	restart: 'catalogRestart',
	logs: 'catalogLogs'
};

/** Title of a result view: what ran, and whether it worked. */
export function runResultTitle(state: CatalogRunState, fallbackName: string): string {
	const name = state.name || fallbackName;
	if (state.message) return t(`run_failed_${state.kind}`, { name });
	return t(`run_done_${state.kind}`, { name });
}

/**
 * What a start, stop or restart dialog shows when it opens: a fresh form when the user opens it (its icon
 * or the row's ⋯ menu), the new result when a result opens it.
 */
export function shownOnOpen<T>(reason: 'user' | 'result', result: T | null): T | null {
	return reason === 'result' ? result : null;
}
