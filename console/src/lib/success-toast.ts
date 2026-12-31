import { toast } from 'svelte-sonner';
import { t } from './i18n';

// Success confirmations show as a toast at the bottom of the window (the Toaster in
// the root layout). Errors stay inline. Each runs once, after its dialog has finished
// closing, so the toast is not announced from inside the dialog.

/** "Saved {entry}." after an image save. `imageSaveView` has already trimmed the name and dropped a blank one. */
export function toastImageSaved(name: string): void {
	toast.success(t('toast_saved', { name }));
}

/** "Saved {name}." after a database's settings are saved (api-v1 v1.91). */
export function toastDatabaseSaved(name: string): void {
	toast.success(t('db_toast_saved', { name }));
}

/** "Backup of {name} started." after Back up now. */
export function toastBackupStarted(name: string): void {
	toast.success(t('db_toast_started', { name }));
}

/** "Restore test of {name} started." after Test restore. */
export function toastTestStarted(name: string): void {
	toast.success(t('db_toast_testing', { name }));
}

/** After the organization's backup storage passed its check and was saved. */
export function toastStorageSaved(): void {
	toast.success(t('bstore_saved'));
}

/** "Saved health checks." after a health-check save. */
export function toastHealthSaved(): void {
	toast.success(t('toast_saved_health'));
}

/** "Added {email}." after the Add member dialog succeeds. */
export function toastMemberAdded(email: string): void {
	toast.success(t('toast_member_added', { email }));
}

/** "Saved public addresses." after an entry's routes are confirmed (api-v1 v1.35). */
export function toastRoutesSaved(): void {
	toast.success(t('toast_saved_routes'));
}

/** "Renamed {old} to {new}." after a host rename (api-v1 v1.38). */
export function toastHostRenamed(from: string, to: string): void {
	toast.success(t('toast_host_renamed', { from, to }));
}

/** "Removed {host}." after a revoked host is removed from the lists (api-v1 v1.40). */
export function toastHostRemoved(name: string): void {
	toast.success(t('toast_removed', { name }));
}

/** "Deleted version sha256:… (n tags)." after an image version delete (api-v1 v1.45). */
export function toastVersionDeleted(shortDigest: string, tags: number): void {
	toast.success(t('toast_version_deleted', { digest: shortDigest, count: tags }));
}

/** "Verified {domain}." after a domain's Verify finds its TXT record (api-v1 v1.35). */
export function toastDomainVerified(name: string): void {
	toast.success(t('toast_verified', { name }));
}

/** "Saved alerts." after a host's Alerts card is saved (api-v1 v1.49). */
export function toastAlertsSaved(): void {
	toast.success(t('toast_saved_alerts'));
}

/** "Cloned {source} as {name}." after a clone (api-v1 v1.66); the new entry's Edit dialog opens next. */
export function toastCloned(source: string, name: string): void {
	toast.success(t('toast_cloned', { source, name }));
}

/**
 * "{host}: bot-agent {version} is running." after an agent upgrade succeeds (api-v1 v1.48). The reload that follows
 * drops the Upgrade button and its inline outcome (nothing is left to upgrade), so the toast is what stays.
 */
export function toastAgentUpgraded(host: string, text: string): void {
	toast.success(t('toast_agent_upgraded', { host, text }));
}

/** "Removed {entry} from {host}." after Remove container on the host's Services tab. */
export function toastContainerRemoved(entry: string, host: string): void {
	toast.success(t('toast_container_removed', { entry, host }));
}

/** After Protection is turned on or off in a project's settings (api-v1 v1.103). */
export function toastProtection(on: boolean): void {
	toast.success(t(on ? 'prot_turned_on' : 'prot_turned_off'));
}

/** After Lock now on a project's page. */
export function toastLocked(): void {
	toast.success(t('prot_locked'));
}

/** After a person ended an AI agent's access to a database (api-v1 v1.129). */
export function toastSqlAccessEnded(): void {
	toast.success(t('sql_access_ended'));
}

/** "Database jobs is off for this project.", after a project's switch of a built-in service. */
export function toastBuiltInSwitch(on: boolean, name: string): void {
	toast.success(t(on ? 'builtin_toast_on' : 'builtin_toast_off', { name }));
}

/** "Deploying Web server on pi1." or "Stopping …", after a built-in service was switched on a host. */
export function toastBuiltIn(action: 'deploy' | 'stop', name: string, host: string): void {
	toast.success(t(`builtin_toast_${action}`, { name, host }));
}

/** After a project's limit for its logs is saved (api-v1 v1.153). */
export function toastLogLimitSaved(on: boolean): void {
	toast.success(t(on ? 'loglimit_saved' : 'loglimit_saved_off'));
}
