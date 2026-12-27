// What the waiting room says while a visitor is in line (Joe, 2026-12-27: like a game's loading screen, not plain).
// Jokes only: the place in line and the time are said plainly beside them.
export const WAITING_LINES = [
	'Our robots are cleaning the last visitor’s room.',
	'Fluffing the pillows in room 7.',
	'Sweeping up leftover containers.',
	'Checking under the bed for stray processes.',
	'Teaching the broken version to break politely.',
	'Polishing the rollback button. It gets pressed a lot.',
	'Warming up version 2. Version 1 says it isn’t jealous.',
	'Counting the rooms again. Still 12.',
	'Putting the health check on a treadmill.',
	'Asking the last visitor nicely to find the exit.',
	'Feeding the hamsters that power the server. Kidding, it’s Linux.',
	'Hiding the big red button.',
	'Ironing the log lines.',
	'Leaving a mint on your keyboard.',
	'Reminding the robots that you’re next. Well, nearly.'
] as const;

/** How long one line stays. */
export const LINE_MS = 6000;

/** The line to show after `ms` in the room, from a random `start` so that two visits differ. */
export function waitingLine(start: number, ms: number): string {
	return WAITING_LINES[(start + Math.floor(Math.max(0, ms) / LINE_MS)) % WAITING_LINES.length];
}

/** "About 6 minutes." from seconds, always rounded up; a rough guide. */
export function aboutText(seconds: number): string {
	const minutes = Math.max(1, Math.ceil(seconds / 60));
	return minutes === 1 ? 'About a minute to go.' : `About ${minutes} minutes to go.`;
}
