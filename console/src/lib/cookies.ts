/** One cookie's value from `document.cookie`, or undefined (also during a test or outside the browser). */
export function readCookie(name: string): string | undefined {
	if (typeof document === 'undefined') return undefined;
	for (const part of document.cookie.split(';')) {
		const at = part.indexOf('=');
		if (at < 0 || part.slice(0, at).trim() !== name) continue;
		try {
			return decodeURIComponent(part.slice(at + 1).trim());
		} catch {
			return undefined;
		}
	}
	return undefined;
}
