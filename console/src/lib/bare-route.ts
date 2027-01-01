/**
 * The pages where a person approves one thing (docs/spec-approve-pages.md): the layout draws each alone, with only the
 * logo around it. As the route folders spell them, so the layout asks with `page.route.id` and the kit guard with the
 * same words. A new approve page joins this list and shows the kit's `ApprovalWho`. The pages under `/save/` hold one
 * change from an AI agent's link to save (docs/spec-save-pages.md).
 */
const BARE_ROUTES = new Set(['/setup/[id]', '/remove/[id]', '/unlock/[id]', '/sql/[id]', '/host-session/[id]', '/host-command/[id]', '/fill/[id]', '/fill-file/[id]', '/copy/[id]', '/copy-volume/[id]', '/database/[id]', '/restore/[id]', '/move/[id]', '/connect/[id]', '/backup-storage/[id]', '/device', '/enroll', '/enroll/[id]', '/oauth/consent', '/save/log-limit', '/save/alerts']);

export function isBareRoute(route: string | null): boolean {
	return route !== null && BARE_ROUTES.has(route);
}
