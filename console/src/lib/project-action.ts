import type { DatabaseFailure } from '$lib/actions/database-actions';
import type {
	CatalogGrant,
	CatalogPreview,
	CatalogRestart,
	ImageDeploy,
	ImageLogs,
	ImageStatus,
	ImageWorkload,
	InviteRole,
	PendingConfirmation,
	ProbeView,
	ProgramLogs,
	ProgramStatus
} from '$lib/api-types';
import { nextFormDialog, type DialogState } from '$lib/dialog-open';
import type { ImageDraft, KnownSet } from '$lib/image-spec';
import type { ImageDigestResult, ImageTagsResult } from '$lib/image-tags';
import type { HostPolicySnippet, ImageAccessResult, Readiness } from '$lib/settings-auto';

export type ProjectScope = 'hosts' | 'catalog' | 'databases' | 'members' | 'settings';

/** The dialog form an action result belongs to. Its message shows in that dialog, not on the page. */
export type ActionField = 'addMember';

/** Catalog actions on a copy row. A container's status is the row's badge tooltip, not an action. */
export type CatalogRunKind = 'run' | 'stop' | 'restart' | 'logs';

export type CatalogDraft = {
	name: string;
	command: string;
	shell: boolean;
	dir: string;
	runAs: string;
	port: string;
	restart: CatalogRestart;
	env: Array<{ key: string; value: string }>;
	/** Env set names in resolve order, and secret env rows (api-v1 v1.22). References only, never values. */
	envSets: string[];
	secrets: Array<{ key: string; set: string; name: string }>;
};

/** Create or edit dialog after a preview or a failed save. */
export type CatalogEditorState = {
	mode: 'create' | 'edit';
	name: string | null;
	draft: CatalogDraft;
	preview: CatalogPreview | null;
	previewMessage: string | null;
	message: string | null;
};

/** Start, stop, restart, logs, or status dialog on a copy row. A new `resultId` opens it again. */
export type CatalogRunState = {
	name: string;
	/** The row's host. Empty when the posted host id was not valid. */
	hostId: string;
	/** The copy's service row that posted it, or null for a not-running item (no row yet). */
	serviceId: string | null;
	kind: CatalogRunKind;
	resultId: string;
	status: ProgramStatus | ImageStatus | null;
	logs: ProgramLogs | ImageLogs | null;
	message: string | null;
};

/** Create or edit dialog for a container entry, after a failed save. */
export type ImageEditorState = {
	mode: 'create' | 'edit';
	name: string | null;
	draft: ImageDraft;
	message: string | null;
	field: string | null;
};

/** Deploy drawer. A new `resultId` opens it again. History is the last deploys, newest first. */
export type ImageDeployState = {
	name: string;
	resultId: string;
	hostId: string;
	workload: ImageWorkload;
	waitSec: number;
	outcome: ImageDeploy | null;
	status: ImageStatus | null;
	lines: string[];
	/** Null means the action did not load history, so the drawer keeps the list it has. */
	history: ImageDeploy[] | null;
	confirmation: PendingConfirmation | null;
	/** Which call the confirmation continues. Remove stays on the short timeout. */
	confirmKind: 'deploy' | 'rollback' | 'remove' | null;
	message: string | null;
	/** The wait ended before the operation did: `message` says it is still running, which is not a failure. */
	stillRunning?: boolean;
	/** A conflict with a running operation (api-v1 v1.42 item 2): its times, so the Notice shows them in local time. */
	conflict?: ConflictTimes | null;
};

export type ConflictTimes = { started_at: string; ends_by: string };

/** Permissions drawer. `loaded` is false when the grant list could not be read. */
export type CatalogPermissionsState = {
	name: string;
	grants: CatalogGrant[];
	message: string | null;
	loaded: boolean;
};

/** The Deploy log view's answer: the row and its stored lines, or a message. `lines` null: no logs or deploy action. */
export type DeployLogState = {
	deployId: string;
	hostId: string;
	deploy: ImageDeploy | null;
	lines: string[] | null;
	message: string | null;
	/** The API has no such deploy; `message` says so. */
	missing?: boolean;
};

export type ProjectActionData = Partial<DatabaseFailure> & {
	scope: ProjectScope;
	/** Set by addMember. */
	field?: ActionField;
	message?: string;
	confirmHostId?: string;
	probe?: ProbeView;
	probeServiceId?: string;
	/** Set when the probe was the editor's unsaved row, not a saved check id. */
	editorProbe?: boolean;
	/** Draft row the editor probe ran against. Null when the form did not send one. */
	probeIndex?: number | null;
	/** Editor probe error shown on that row. Field errors use `healthMessage` instead. */
	probeMessage?: string | null;
	renameServiceId?: string;
	displayName?: string;
	/** Health-check dialog stays open for this service. */
	healthServiceId?: string;
	healthField?: string | null;
	healthIndex?: number | null;
	healthMessage?: string | null;
	/** Set only on the create-invite action result. A reload drops it. */
	inviteUrl?: string;
	inviteRole?: InviteRole;
	inviteMessage?: string;
	catalogEditor?: CatalogEditorState;
	catalogAction?: CatalogRunState;
	permissions?: CatalogPermissionsState;
	imageEditor?: ImageEditorState;
	imageDeploy?: ImageDeployState;
	/** One stored deploy and its log tail for the Deploy log view (api-v1 v1.67). */
	deployLog?: DeployLogState;
	/** Names and key names only. Values are never included. */
	catalogSets?: KnownSet[];
	catalogSetsMessage?: string | null;
	/** File names only. Content is never included. */
	catalogFiles?: Array<{ name: string }>;
	catalogFilesMessage?: string | null;
	/** Registry tags for the Image field: tag names and a message key only. */
	catalogImageTags?: ImageTagsResult;
	/** Digest of a picked tag, or a message key. */
	catalogImageDigest?: ImageDigestResult;
	/** Plain file content from View. Secret files never set this. */
	viewedFile?: { name: string; content: string } | null;
	/** Which settings form failed. The secret field is cleared either way. `merge` is Add variables; `settingsName` is its set. */
	settingsField?: 'dotenv' | 'token' | 'file' | 'merge' | null;
	/** File a delete failure belongs to (the notice sits on that row), or the set of an Add variables failure. */
	settingsName?: string | null;
	/** api-v1 v1.29: a Disconnect whose GitHub revoke failed. */
	githubNote?: 'revoke_failed';
	/** api-v1 v1.29 lookups for the image field, the readiness list and Allow on host (names and statuses only). */
	imageAccess?: ImageAccessResult | null;
	/** With a Connect GitHub line: whether the API offers Connect GitHub. */
	imageAccessGitHub?: boolean;
	readiness?: Readiness | null;
	readinessMessage?: string | null;
	/** With a Connect GitHub fix: whether the API offers Connect GitHub. */
	readinessGitHub?: boolean;
	hostPolicy?: HostPolicySnippet | null;
	hostPolicyMessage?: string | null;
};

export type RenameOpenState = DialogState;

/**
 * Polled `failed` flag. Success is not this flag: a redirect looks idle,
 * and the form callback passes `success` to `nextFormDialog` directly.
 */
export function nextRenameOpen(state: RenameOpenState, failed: boolean): RenameOpenState {
	const next = nextFormDialog(state, failed ? 'failure' : 'idle');
	return { open: next.open, sawFailure: next.sawFailure };
}

/** Page mapping from an action result. Success (no form, or no rename id) leaves the dialog closed. */
export function servicesRenameView(action: ProjectActionData | null): {
	renameServiceId: string | null;
	typedName: string | null;
	open: boolean;
} {
	if (action?.scope !== 'catalog' || action.renameServiceId == null) {
		return { renameServiceId: null, typedName: null, open: false };
	}
	return {
		renameServiceId: action.renameServiceId,
		typedName: action.displayName != null ? action.displayName : null,
		open: true
	};
}
