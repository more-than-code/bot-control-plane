import { t } from '$lib/i18n';

/** The breadcrumbs of a page opened from the account menu: the menu's name, which is not a link, then `items`. */
export function accountTrail(...items: { label: string; href?: string }[]) {
	return [{ label: t('shell_account_menu') }, ...items];
}
