import type { TextKey } from './i18n.ts';

// What the waiting room says while a visitor is in line (Joe, 2026-12-27: like a game's loading screen, not plain).
// Jokes only: the place in line and the time are said plainly beside them. In another language a joke is written anew,
// not translated word for word.
export const WAITING_LINES = [
	'wait_cleaning', 'wait_pillows', 'wait_containers', 'wait_processes', 'wait_politely', 'wait_button', 'wait_jealous', 'wait_counting',
	'wait_treadmill', 'wait_exit', 'wait_hamsters', 'wait_red_button', 'wait_ironing', 'wait_mint', 'wait_next'
] as const satisfies TextKey[];

/** How long one line stays. */
export const LINE_MS = 6000;

/** The line to show after `ms` in the room, from a random `start` so that two visits differ. */
export function waitingLine(start: number, ms: number): (typeof WAITING_LINES)[number] {
	return WAITING_LINES[(start + Math.floor(Math.max(0, ms) / LINE_MS)) % WAITING_LINES.length];
}

/** Seconds as whole minutes, always rounded up and never 0; a rough guide. */
export const aboutMinutes = (seconds: number): number => Math.max(1, Math.ceil(seconds / 60));
