/** Pages that show without a session: sign-in and the email account pages. */
const PUBLIC_PAGES = new Set(['/signin', '/signup', '/verify', '/forgot', '/reset']);

export function isPublicPage(pathname: string): boolean {
	return PUBLIC_PAGES.has(pathname);
}
