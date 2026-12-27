/** Pages that show without a session: sign-in, the email account pages and the help on ways to sign in. */
const PUBLIC_PAGES = new Set(['/signin', '/signup', '/verify', '/forgot', '/reset', '/add-email', '/help/sign-in']);

export function isPublicPage(pathname: string): boolean {
	return PUBLIC_PAGES.has(pathname);
}
