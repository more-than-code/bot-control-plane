/** Runs `change`, then puts the browser's saved value of `key` back as it was: gone, when there was none. */
export async function leaveSaved(key: string, change: () => Promise<void>): Promise<void> {
	let saved: string | null = null;
	try {
		saved = localStorage.getItem(key);
	} catch {
		// Storage turned off: nothing gets saved either.
		return change();
	}
	await change();
	if (saved === null) localStorage.removeItem(key);
	else localStorage.setItem(key, saved);
}
