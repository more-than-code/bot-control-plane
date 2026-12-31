// Package audit writes append-only audit rows. It never records tokens.
package audit

import (
	"context"
	"log/slog"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const (
	ActionSignIn          = "sign_in"
	ActionProjectCreate   = "project.create"
	ActionProjectRename   = "project.rename"
	ActionProjectDelete   = "project.delete"
	ActionProjectTransfer = "project.transfer"
	// ActionProjectPassed is a project whose owner left its organization, now
	// owned by the organization's owner: detail project, from, to (api-v1 v1.126).
	ActionProjectPassed     = "project.owner_passed"
	ActionProjectVisibility = "project.visibility"
	// ActionProjectBuiltIn is a built-in service turned on or off for the
	// project (api-v1 v1.152). Detail: each switch that changed, true for on.
	ActionProjectBuiltIn = "project.built_in"
	ActionMemberAdd      = "member.add"
	ActionMemberUpdate   = "member.update"
	ActionMemberRemove   = "member.remove"
	ActionJoinCreate     = "join_token.create"
	ActionJoinRevoke     = "join_token.revoke"
	ActionInviteCreate   = "invite.create"
	ActionInviteRevoke   = "invite.revoke"
	ActionInviteAccept   = "invite.accept"
	ActionHostEnroll     = "host.enroll"
	ActionHostRevoke     = "host.revoke"
	ActionHostRename     = "host.rename"
	ActionHostArchive    = "host.archive"
	// api-v1 v1.70: an org owner or admin approved or denied an enrol
	// request. Detail: user code, hostname, remote address, grant.
	ActionEnrollApprove = "host.enroll_request.approve"
	ActionEnrollDeny    = "host.enroll_request.deny"
	// ActionHostAlertSettings is a change of a host's alert settings
	// (api-v1 v1.49 item 3). Detail: host and the changed fields.
	ActionHostAlertSettings = "host.alert_settings"
	// api-v1 v1.24 item 8. The old host.share* and catalog approval
	// actions stay readable in history; nothing writes them now.
	ActionHostAccessGrant  = "host.access_grant"
	ActionHostAccessUpdate = "host.access_update"
	ActionHostAccessRevoke = "host.access_revoke"
	ActionOrgCreate        = "org.create"
	ActionOrgRename        = "org.rename"
	ActionOrgHandle        = "org.handle"
	// ActionOrgConvert turns an account into an organization (api-v1 v1.126).
	ActionOrgConvert               = "org.convert"
	ActionOrgDelete                = "org.delete"
	ActionOrgTransfer              = "org.transfer"
	ActionOrgMemberAdd             = "org_member.add"
	ActionOrgMemberUpdate          = "org_member.update"
	ActionOrgMemberRemove          = "org_member.remove"
	ActionOrgJoinCreate            = "org_join_token.create"
	ActionOrgJoinRevoke            = "org_join_token.revoke"
	ActionHealthChecks             = "health_checks.replace"
	ActionHealthConfirmation       = "health_checks.confirmation_issued"
	ActionServiceRename            = "service.rename"
	ActionSnapshot                 = "host.snapshot"
	ActionProbe                    = "service.probe"
	ActionDeviceApprove            = "device.approve"
	ActionDeviceDeny               = "device.deny"
	ActionOAuthRegister            = "oauth.client_register"
	ActionOAuthAuthorize           = "oauth.authorize"
	ActionOAuthTokenRevoke         = "oauth.token_revoke"
	ActionOAuthRefreshReuse        = "oauth.refresh_reuse"
	ActionOAuthProjectView         = "oauth.project_view"
	ActionCatalogCreate            = "catalog.create"
	ActionCatalogUpdate            = "catalog.update"
	ActionCatalogDelete            = "catalog.delete"
	ActionCatalogWriteConfirmation = "catalog.write_confirmation_issued"
	ActionCatalogPermissions       = "catalog.permissions"
	ActionProgramRun               = "program.run"
	ActionProgramStop              = "program.stop"
	ActionProgramRestart           = "program.restart"
	ActionProgramConfirmation      = "program.confirmation_issued"
	ActionCatalogDeploy            = "catalog.deploy"
	ActionCatalogRollback          = "catalog.rollback"
	ActionCatalogRemove            = "catalog.remove"
	ActionCatalogAutoRestart       = "catalog.auto_restart"
	ActionCatalogAutoRollback      = "catalog.auto_rollback"
	ActionCatalogAutoGaveUp        = "catalog.auto_gave_up"
	// ActionCatalogAutoLogLimit is a container the agent made new, or a job's
	// that it removed, to keep the project's limit on its logs (api-v1 v1.153).
	ActionCatalogAutoLogLimit = "catalog.auto_log_limit"
	// ActionProjectLogLimit is a change of that limit.
	ActionProjectLogLimit = "project.log_limit"
	ActionEnvSetReplace   = "env_set.replace"
	ActionEnvSetMerge     = "env_set.merge"
	ActionEnvSetKeyPut    = "env_set.key_put"
	ActionEnvSetKeyDelete = "env_set.key_delete"
	ActionEnvSetKeySecret = "env_set.key_secret"
	ActionEnvSetKeyReveal = "env_set.key_reveal"
	// ActionEnvSetKeyRevealRefused is a refused reveal-again (api-v1
	// v1.81): detail set, key and reason role, step_up or rate.
	ActionEnvSetKeyRevealRefused = "env_set.key_reveal_refused"
	// Passkeys (api-v1 v1.81). The rows carry no project or org; the person
	// reads their own in the Passkeys section and the bell. Detail names
	// the passkey id and name, never a credential id, key or challenge.
	ActionPasskeyAdd              = "passkey.add"
	ActionPasskeyRemove           = "passkey.remove"
	ActionPasskeyCheck            = "passkey.check"
	ActionPasskeyRemovalRequested = "passkey.removal_requested"
	ActionPasskeyRemovalCancelled = "passkey.removal_cancelled"
	// ActionServerSettingsRead is the server's owner opening the Server
	// settings page (api-v1 v1.102). It has no detail.
	ActionServerSettingsRead = "server_settings.read"
	// The owner saving or clearing a setting there (api-v1 v1.118). Detail:
	// group and settings, their names, never a value; a refusal after the
	// passkey check is denied with its code.
	ActionServerSettingsSave  = "server_settings.save"
	ActionServerSettingsClear = "server_settings.clear"
	// ActionRecoveryKeyConfirm is the server's owner confirming a recovery key
	// (api-v1 v1.144). Detail: fingerprint.
	ActionRecoveryKeyConfirm = "server_settings.recovery_key"
	// ActionUsersActivityRead is the server's owner opening the page about
	// one user (api-v1 v1.113). Detail: user, the account's id.
	ActionUsersActivityRead = "users.activity_read"
	// Reports about Deploybot itself (api-v1 v1.115). Detail holds the
	// report's id or code, never its text.
	ActionReportSend         = "report.send"
	ActionReportAdd          = "report.add"
	ActionReportDelete       = "report.delete"
	ActionReportLookup       = "report.lookup"
	ActionFeedbackConnect    = "feedback.connect"
	ActionFeedbackDisconnect = "feedback.disconnect"
	// What visitors ask (api-v1 v1.133): the owner deletes one kept chat, or all
	// with their summaries, and makes or removes the demo server's key. No text.
	ActionVisitorChatDelete  = "visitor_chat.delete"
	ActionVisitorChatsDelete = "visitor_chat.delete_all"
	ActionVisitorKeyMake     = "visitor_key.make"
	ActionVisitorKeyRemove   = "visitor_key.remove"
	// ActionAssistantChatDelete is a person deleting a chat with the support
	// agent (api-v1 v1.116). Detail: chat, its id.
	ActionAssistantChatDelete = "assistant_chat.delete"
	// ActionAssistantLogsRead is the support agent reading an entry's log lines
	// from a host for the person in its chat. Detail: entry and chat, its id;
	// never a line.
	ActionAssistantLogsRead = "assistant_chat.logs_read"
	// api-v1 v1.124: a person confirms or cancels a change the assistant
	// prepared. A confirmed change also has the rows of the change itself.
	ActionAssistantActionConfirm = "assistant_action.confirm"
	ActionAssistantActionCancel  = "assistant_action.cancel"
	// Accounts (api-v1 v1.84). The rows carry no project or org; the bell
	// reads the person's own. Detail never holds a password, a token or an
	// address typed on a failed attempt.
	ActionAccountVerified       = "account.verified"
	ActionAccountPasswordReset  = "account.password_reset"
	ActionAccountIdentityLinked = "account.identity_linked"
	// ActionAccountIdentityRemoved is a sign-in method taken off (api-v1 v1.97).
	ActionAccountIdentityRemoved = "account.identity_removed"
	// ActionSessionSignOutAll is Sign out everywhere (api-v1 v1.81).
	ActionSessionSignOutAll = "session.signout_all"
	// A person's own name and picture (api-v1 v1.123). Detail never holds
	// the name.
	ActionProfileName          = "profile.name"
	ActionProfilePicture       = "profile.picture"
	ActionProfilePictureRemove = "profile.picture_remove"
	// ActionEnvSetKeyRegenerate replaces a secret value with a generated
	// one (api-v1 v1.54); detail set, key, kind and used_by, never a value.
	ActionEnvSetKeyRegenerate     = "env_set.key_regenerate"
	ActionEnvSetCreate            = "env_set.create"
	ActionEnvSetWriteConfirmation = "env_set.write_confirmation_issued"
	ActionEnvSetDelete            = "env_set.delete"
	// ActionEnvSetUpdate is a confirmed update_env_set plan (api-v1 v1.33
	// item 1). Detail names keys per action, never a value.
	ActionEnvSetUpdate = "env_set.update"
	ActionEnvSetList   = "env_set.list"
	ActionEnvSetGet    = "env_set.get"
	// Value requests (api-v1 v1.28). The fill itself is env_set.key_put
	// with detail via "value_request".
	ActionEnvSetValueRequested       = "env_set.value_requested"
	ActionEnvSetValueRequestDeclined = "env_set.value_request_declined"
	// Copy requests (api-v1 v1.90). Detail names projects by slug, sets and
	// keys, never a value or the reason. The target's own row of a copied key
	// is env_set.key_put with detail via "copy_request".
	ActionEnvSetCopyRequested = "env_set.copy_requested"
	ActionEnvSetKeyCopyOut    = "env_set.key_copy_out"
	ActionEnvSetCopyDeclined  = "env_set.copy_declined"
	// ActionEnvSetCopyRefused is a refused approval, on the source project:
	// detail request and reason passkey, role or rate.
	ActionEnvSetCopyRefused = "env_set.copy_refused"
	// Database backups (api-v1 v1.91). Detail holds names only: never a URL,
	// a key, a link or a reason a person wrote.
	ActionBackupStorageSet      = "backup_storage.set"
	ActionBackupStorageRemove   = "backup_storage.remove"
	ActionBackupRecoveryKeyMade = "backup_storage.recovery_key_made"
	ActionDatabasePut           = "database.put"
	ActionDatabaseRemove        = "database.remove"
	ActionDatabaseBackup        = "database.backup"
	ActionDatabaseTest          = "database.test"
	// ActionDatabaseRestore is an approved restore, ActionDatabaseRestored
	// its outcome.
	ActionDatabaseRestore  = "database.restore"
	ActionDatabaseRestored = "database.restored"
	// ActionDatabaseMove is an approved move, ActionDatabaseMoved its outcome.
	// Both projects get both.
	ActionDatabaseMove      = "database.move"
	ActionDatabaseMoved     = "database.moved"
	ActionDatabaseRequested = "database.requested"
	ActionDatabaseDeclined  = "database.request_declined"
	// ActionVolumeCopy is an approved copy of a volume, ActionVolumeCopied its
	// outcome (api-v1 v1.141).
	ActionVolumeCopy          = "volume.copy"
	ActionVolumeCopied        = "volume.copied"
	ActionVolumeCopyRequested = "volume.copy_requested"
	ActionVolumeCopyDeclined  = "volume.copy_declined"
	ActionRegistryPut         = "registry.put"
	ActionRegistryDelete      = "registry.delete"
	// Connect GitHub (api-v1 v1.29). Detail never holds the token.
	ActionRegistryGitHubConnected    = "registry.github_connected"
	ActionRegistryGitHubDisconnected = "registry.github_disconnected"
	// ActionRegistryGitHubRefreshRejected is GitHub rejecting a stored
	// refresh token (api-v1 v1.43 item 2). Detail is {"host"}.
	ActionRegistryGitHubRefreshRejected = "registry.github_refresh_rejected"
	// ActionRegistryImageVersionDeleted is one ghcr.io package version
	// deleted (api-v1 v1.45 §8). Detail: host, package, version_id, digest,
	// tags, via.
	ActionRegistryImageVersionDeleted = "registry.image_version_deleted"
	ActionFilePut                     = "file.put"
	// Host config files (api-v1 v1.44 item 7). Detail never holds content,
	// a value or a secret file's hash.
	ActionHostFileSave  = "host_file.save"
	ActionHostFileApply = "host_file.apply"
	// Agent upgrades (api-v1 v1.48 item 5). Detail: host, from and to on a
	// start (allowed, or denied with the refusal as error_code); host, to,
	// state and reason when the row settles.
	ActionHostAgentUpgrade       = "host.agent_upgrade"
	ActionHostAgentUpgradeResult = "host.agent_upgrade_result"
	// Docker usage (api-v1 v1.59 item 2). Detail: host; error_code is the
	// refusal or failure code.
	ActionHostDockerUsage = "host.docker_usage"
	// The host check (api-v1 v1.87). Detail: host and, when a report was
	// made, items and worth_a_look (counts); error_code is the refusal code.
	ActionHostCheck = "host.check"
	// Images deleted from a host (api-v1 v1.89). Detail: host and images, each
	// with its id, names and result; error_code is the refusal or failure code.
	ActionHostImageCleanup = "host.image_cleanup"
	// Console host policy (api-v1 v1.51). Detail: host, the change
	// (edge_from, edge_to, images_added, images_removed, projects_added,
	// projects_removed), the refusal reason on a denied start; host and
	// outcome (applied, rolled_back, unknown) when it settles.
	ActionHostPolicyApply  = "host.policy_apply"
	ActionHostPolicyResult = "host.policy_result"
	ActionFileDelete       = "file.delete"
	// File requests (api-v1 v1.30). The fill itself is file.put with
	// detail via "file_request".
	ActionFileRequested       = "file.requested"
	ActionFileRequestDeclined = "file.request_declined"
	ActionDelegatedDenied     = "delegated.denied"
	// ActionConsoleCSRFDenied is a cookie-authenticated console write
	// refused by the CSRF rule (api-v1 v1.65).
	ActionConsoleCSRFDenied = "console.csrf_denied"
	// ActionServiceOwnerConflict is an owned services report that would have
	// moved a row of another project, or an org-level row of the same
	// container or unit (review A2, api-v1 v1.69).
	ActionServiceOwnerConflict = "service.owner_conflict"
	// ActionServiceOwnerTakeover is an org-level discovered row of a
	// different container or unit renamed so an owned report could take its
	// name (api-v1 v1.69).
	ActionServiceOwnerTakeover = "service.owner_takeover"
	// ActionServiceOwnerRenamed is an owned row stored under
	// <slug>-<entry> because a row of another project holds the entry's
	// name on the host (api-v1 v1.73).
	ActionServiceOwnerRenamed = "service.owner_renamed"

	ViaConsole = "console"
	ViaMCP     = "mcp"
	ViaAgent   = "agent"
	ViaSystem  = "system"
	// ViaAssistant is what a person did, or was refused, with the console's
	// assistant (api-v1 v1.124).
	ViaAssistant = "assistant"

	DecisionAllowed = "allowed"
	DecisionDenied  = "denied"
)

// OwnerConflictWindow is how long an identical service.owner_conflict (same
// service, reported project and entry) is not audited again. Agents resend
// their report every 300 s, so a stuck service would otherwise write about
// 288 rows a day (review batch 2, item 30).
const OwnerConflictWindow = 24 * time.Hour

// Writer appends audit rows. A write failure is logged and not returned:
// the caller's HTTP result must not depend on the audit insert succeeding
// after the action has already committed. Callers that need the insert to
// be part of the action use the store directly inside the same transaction.
// Phase 1 records the audit after the action.
type Writer struct {
	Store store.Store
	Log   *slog.Logger
	Now   func() time.Time
}

// Record inserts one audit row. Nil detail becomes an empty object.
func (w Writer) Record(ctx context.Context, row store.AuditRow) {
	if w.Store == nil {
		return
	}
	if row.At.IsZero() && w.Now != nil {
		row.At = w.Now()
	}
	if row.At.IsZero() {
		row.At = time.Now().UTC()
	}
	if row.Detail == nil {
		row.Detail = map[string]any{}
	}
	if mark, ok := ctx.Value(requestMarkKey{}).(requestMark); ok {
		// A copy: the caller may share its detail map.
		detail := make(map[string]any, len(row.Detail)+2)
		for k, v := range row.Detail {
			detail[k] = v
		}
		detail["via"] = mark.via
		detail[mark.via] = mark.ref
		row.Detail = detail
	}
	if mark, ok := ctx.Value(assistantKey{}).(assistantMark); ok {
		detail := make(map[string]any, len(row.Detail)+2)
		for k, v := range row.Detail {
			detail[k] = v
		}
		detail["chat"] = mark.chat
		if mark.action != "" {
			detail["chat_action"] = mark.action
		}
		row.Via, row.Detail = ViaAssistant, detail
	}
	if ref := unlockRef(ctx); ref != "" {
		detail := make(map[string]any, len(row.Detail)+1)
		for k, v := range row.Detail {
			detail[k] = v
		}
		detail["unlock"] = ref
		row.Detail = detail
	}
	if err := w.Store.InsertAudit(ctx, row); err != nil {
		log := w.Log
		if log == nil {
			log = slog.Default()
		}
		log.Error("audit write failed", "action", row.Action)
	}
}
