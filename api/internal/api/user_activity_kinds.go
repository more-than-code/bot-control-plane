package api

import "github.com/more-than-code/bot-control-plane/api/internal/audit"

// The kinds of action on the page about one user (api-v1 v1.113,
// docs/spec-user-activity.md). The console has a sentence for each. An action
// is never sent by its own name.
const (
	kindDeploy          = "deploy"
	kindRollback        = "rollback"
	kindServiceAdded    = "service_added"
	kindServiceChanged  = "service_changed"
	kindServiceRemoved  = "service_removed"
	kindServiceRun      = "service_run"
	kindProjectMade     = "project_made"
	kindProjectChanged  = "project_changed"
	kindProjectDeleted  = "project_deleted"
	kindOrgMade         = "org_made"
	kindOrgChanged      = "org_changed"
	kindPeopleChanged   = "people_changed"
	kindHostApproved    = "host_approved"
	kindHostTokenMade   = "host_token_made"
	kindHostChanged     = "host_changed"
	kindHostRemoved     = "host_removed"
	kindSecretSaved     = "secret_saved"
	kindFileSaved       = "file_saved"
	kindDomainChanged   = "domain_changed"
	kindRegistryChanged = "registry_changed"
	kindDatabaseChanged = "database_changed"
	kindRequestMade     = "request_made"
	kindRequestAnswered = "request_answered"
	kindRequestTaken    = "request_withdrawn"
	kindAgentConnected  = "agent_connected"
	kindAgentRefused    = "agent_refused"
	kindSignedIn        = "signed_in"
	kindAccountChanged  = "account_changed"
	kindReportSent      = "report_sent"
	kindOther           = "other"
	kindLeftOut         = "" // a read, a plan, or a row the server wrote
)

// activityKinds places every audit action. TestActivityKinds fails when one
// is missing; at run time a missing one counts as kindOther.
var activityKinds = map[string]string{
	audit.ActionCatalogDeploy:      kindDeploy,
	audit.ActionCatalogRollback:    kindRollback,
	audit.ActionCatalogCreate:      kindServiceAdded,
	audit.ActionCatalogUpdate:      kindServiceChanged,
	audit.ActionCatalogPermissions: kindServiceChanged,
	audit.ActionServiceRename:      kindServiceChanged,
	audit.ActionHealthChecks:       kindServiceChanged,
	audit.ActionCatalogDelete:      kindServiceRemoved,
	audit.ActionCatalogRemove:      kindServiceRemoved,
	audit.ActionProgramRun:         kindServiceRun,
	audit.ActionProgramStop:        kindServiceRun,
	audit.ActionProgramRestart:     kindServiceRun,

	audit.ActionProjectCreate:     kindProjectMade,
	audit.ActionProjectRename:     kindProjectChanged,
	audit.ActionProjectTransfer:   kindProjectChanged,
	audit.ActionProjectPassed:     kindProjectChanged,
	audit.ActionProjectVisibility: kindProjectChanged,
	audit.ActionProjectBuiltIn:    kindProjectChanged,
	audit.ActionProjectProtect:    kindProjectChanged,
	audit.ActionProjectUnprotect:  kindProjectChanged,
	audit.ActionUnlockEnd:         kindProjectChanged,
	audit.ActionProjectDelete:     kindProjectDeleted,
	audit.ActionOrgCreate:         kindOrgMade,
	audit.ActionOrgRename:         kindOrgChanged,
	audit.ActionOrgHandle:         kindOrgChanged,
	audit.ActionOrgConvert:        kindOrgChanged,
	audit.ActionOrgTransfer:       kindOrgChanged,
	audit.ActionOrgACMEEmail:      kindOrgChanged,
	audit.ActionOrgDelete:         kindOrgChanged,

	audit.ActionMemberAdd:       kindPeopleChanged,
	audit.ActionMemberUpdate:    kindPeopleChanged,
	audit.ActionMemberRemove:    kindPeopleChanged,
	audit.ActionOrgMemberAdd:    kindPeopleChanged,
	audit.ActionOrgMemberUpdate: kindPeopleChanged,
	audit.ActionOrgMemberRemove: kindPeopleChanged,
	audit.ActionInviteCreate:    kindPeopleChanged,
	audit.ActionInviteRevoke:    kindPeopleChanged,
	audit.ActionInviteAccept:    kindPeopleChanged,

	audit.ActionEnrollApprove:     kindHostApproved,
	audit.ActionJoinCreate:        kindHostTokenMade,
	audit.ActionOrgJoinCreate:     kindHostTokenMade,
	audit.ActionJoinRevoke:        kindHostChanged,
	audit.ActionOrgJoinRevoke:     kindHostChanged,
	audit.ActionEnrollDeny:        kindHostChanged,
	audit.ActionHostRename:        kindHostChanged,
	audit.ActionHostAlertSettings: kindHostChanged,
	audit.ActionHostAccessGrant:   kindHostChanged,
	audit.ActionHostAccessUpdate:  kindHostChanged,
	audit.ActionHostAccessRevoke:  kindHostChanged,
	audit.ActionHostFileSave:      kindHostChanged,
	audit.ActionHostFileApply:     kindHostChanged,
	audit.ActionHostAgentUpgrade:  kindHostChanged,
	audit.ActionHostImageCleanup:  kindHostChanged,
	audit.ActionHostPolicyApply:   kindHostChanged,
	audit.ActionEdgeEnable:        kindHostChanged,
	audit.ActionEdgeDisable:       kindHostChanged,
	audit.ActionHostRevoke:        kindHostRemoved,
	audit.ActionHostArchive:       kindHostRemoved,

	audit.ActionEnvSetReplace:       kindSecretSaved,
	audit.ActionEnvSetMerge:         kindSecretSaved,
	audit.ActionEnvSetKeyPut:        kindSecretSaved,
	audit.ActionEnvSetKeyDelete:     kindSecretSaved,
	audit.ActionEnvSetKeySecret:     kindSecretSaved,
	audit.ActionEnvSetKeyRegenerate: kindSecretSaved,
	audit.ActionEnvSetCreate:        kindSecretSaved,
	audit.ActionEnvSetUpdate:        kindSecretSaved,
	audit.ActionEnvSetDelete:        kindSecretSaved,
	audit.ActionFilePut:             kindFileSaved,
	audit.ActionFileDelete:          kindFileSaved,

	audit.ActionDomainAdd:                   kindDomainChanged,
	audit.ActionDomainVerify:                kindDomainChanged,
	audit.ActionDomainAssign:                kindDomainChanged,
	audit.ActionDomainDelete:                kindDomainChanged,
	audit.ActionRoutesUpdate:                kindDomainChanged,
	audit.ActionRegistryPut:                 kindRegistryChanged,
	audit.ActionRegistryDelete:              kindRegistryChanged,
	audit.ActionRegistryGitHubConnected:     kindRegistryChanged,
	audit.ActionRegistryGitHubDisconnected:  kindRegistryChanged,
	audit.ActionRegistryImageVersionDeleted: kindRegistryChanged,
	audit.ActionBackupStorageSet:            kindDatabaseChanged,
	audit.ActionBackupStorageRemove:         kindDatabaseChanged,
	audit.ActionBackupRecoveryKeyMade:       kindDatabaseChanged,
	audit.ActionDatabasePut:                 kindDatabaseChanged,
	audit.ActionDatabaseRemove:              kindDatabaseChanged,
	audit.ActionDatabaseBackup:              kindDatabaseChanged,
	audit.ActionDatabaseTest:                kindDatabaseChanged,
	audit.ActionDatabaseRestore:             kindDatabaseChanged,
	audit.ActionDatabaseMove:                kindDatabaseChanged,
	audit.ActionVolumeCopy:                  kindServiceChanged,
	audit.ActionSQLRun:                      kindDatabaseChanged,

	audit.ActionEnvSetValueRequested:           kindRequestMade,
	audit.ActionEnvSetCopyRequested:            kindRequestMade,
	audit.ActionFileRequested:                  kindRequestMade,
	audit.ActionDatabaseRequested:              kindRequestMade,
	audit.ActionVolumeCopyRequested:            kindRequestMade,
	audit.ActionRegistryGitHubConnectRequested: kindRequestMade,
	audit.ActionSetupRequestCreate:             kindRequestMade,
	audit.ActionRemovalRequestCreate:           kindRequestMade,
	audit.ActionHostApprovalCreate:             kindRequestMade,
	audit.ActionUnlockRequest:                  kindRequestMade,
	audit.ActionSQLAccessRequest:               kindRequestMade,
	audit.ActionSQLChangeRequest:               kindRequestMade,
	audit.ActionHostSessAsk:                    kindRequestMade,
	audit.ActionHostCmdAsk:                     kindRequestMade,
	audit.ActionRequestWithdraw:                kindRequestTaken,
	audit.ActionEnvSetValueRequestDeclined:     kindRequestAnswered,
	audit.ActionEnvSetCopyDeclined:             kindRequestAnswered,
	audit.ActionEnvSetCopyRefused:              kindRequestAnswered,
	audit.ActionFileRequestDeclined:            kindRequestAnswered,
	audit.ActionDatabaseDeclined:               kindRequestAnswered,
	audit.ActionVolumeCopyDeclined:             kindRequestAnswered,
	audit.ActionRegistryGitHubConnectDeclined:  kindRequestAnswered,
	audit.ActionSetupRequestApprove:            kindRequestAnswered,
	audit.ActionSetupRequestDecline:            kindRequestAnswered,
	audit.ActionRemovalRequestApprove:          kindRequestAnswered,
	audit.ActionRemovalRequestDecline:          kindRequestAnswered,
	audit.ActionHostApprovalApprove:            kindRequestAnswered,
	audit.ActionHostApprovalDecline:            kindRequestAnswered,
	audit.ActionUnlockApprove:                  kindRequestAnswered,
	audit.ActionUnlockDecline:                  kindRequestAnswered,
	audit.ActionSQLAccessApprove:               kindRequestAnswered,
	audit.ActionSQLAccessDecline:               kindRequestAnswered,
	audit.ActionSQLAccessEnd:                   kindRequestAnswered,
	audit.ActionSQLChangeApprove:               kindRequestAnswered,
	audit.ActionSQLChangeDecline:               kindRequestAnswered,
	audit.ActionHostSessYes:                    kindRequestAnswered,
	audit.ActionHostSessNo:                     kindRequestAnswered,
	audit.ActionHostCmdYes:                     kindRequestAnswered,
	audit.ActionHostCmdNo:                      kindRequestAnswered,
	audit.ActionHostCmdSend:                    kindRequestAnswered,

	audit.ActionOAuthAuthorize:          kindAgentConnected,
	audit.ActionDeviceApprove:           kindAgentConnected,
	audit.ActionDelegatedDenied:         kindAgentRefused,
	audit.ActionSignIn:                  kindSignedIn,
	audit.ActionDeviceDeny:              kindAccountChanged,
	audit.ActionOAuthTokenRevoke:        kindAccountChanged,
	audit.ActionPasskeyAdd:              kindAccountChanged,
	audit.ActionPasskeyRemove:           kindAccountChanged,
	audit.ActionPasskeyRemovalRequested: kindAccountChanged,
	audit.ActionPasskeyRemovalCancelled: kindAccountChanged,
	audit.ActionAccountVerified:         kindAccountChanged,
	audit.ActionAccountPasswordReset:    kindAccountChanged,
	audit.ActionAccountIdentityLinked:   kindAccountChanged,
	audit.ActionAccountIdentityRemoved:  kindAccountChanged,
	audit.ActionSessionSignOutAll:       kindAccountChanged,
	audit.ActionProfileName:             kindAccountChanged,
	audit.ActionProfilePicture:          kindAccountChanged,
	audit.ActionProfilePictureRemove:    kindAccountChanged,

	audit.ActionReportSend:          kindReportSent,
	audit.ActionReportAdd:           kindReportSent,
	audit.ActionReportDelete:        kindReportSent,
	audit.ActionAssistantChatDelete: kindOther,
	audit.ActionFeedbackConnect:     kindOther,
	audit.ActionFeedbackDisconnect:  kindOther,
	audit.ActionVisitorChatDelete:   kindOther,
	audit.ActionVisitorChatsDelete:  kindOther,
	audit.ActionVisitorKeyMake:      kindOther,
	audit.ActionVisitorKeyRemove:    kindOther,

	audit.ActionRelaySet:      kindHostChanged,
	audit.ActionRelayDelete:   kindHostChanged,
	audit.ActionRelayLeft:     kindHostChanged,
	audit.ActionRelayHostOff:  kindHostChanged,
	audit.ActionRelayHostOn:   kindHostChanged,
	audit.ActionHostSessCmd:   kindHostChanged,
	audit.ActionHostCmdRun:    kindLeftOut, // the server's own
	audit.ActionHostCmdDelete: kindLeftOut, // often the server's own
	audit.ActionHostSessEnd:   kindLeftOut, // often the server's own
	audit.ActionHostSessOpen:  kindLeftOut,
	audit.ActionHostSessFail:  kindLeftOut,
	audit.ActionRelayConnect:  kindLeftOut,

	// Reads and checks.
	audit.ActionReportLookup:           kindLeftOut,
	audit.ActionAssistantLogsRead:      kindLeftOut,
	audit.ActionAssistantActionConfirm: kindLeftOut, // the change has its own row, as from the console
	audit.ActionAssistantActionCancel:  kindLeftOut,
	audit.ActionSnapshot:               kindLeftOut,
	audit.ActionProbe:                  kindLeftOut,
	audit.ActionHostDockerUsage:        kindLeftOut,
	audit.ActionEdgeLogs:               kindLeftOut,
	audit.ActionHostCheck:              kindLeftOut,
	audit.ActionEnvSetList:             kindLeftOut,
	audit.ActionEnvSetGet:              kindLeftOut,
	audit.ActionEnvSetKeyReveal:        kindLeftOut,
	audit.ActionEnvSetKeyRevealRefused: kindLeftOut,
	audit.ActionPasskeyCheck:           kindLeftOut,
	audit.ActionServerSettingsRead:     kindLeftOut,
	audit.ActionServerSettingsSave:     kindOther,
	audit.ActionServerSettingsClear:    kindOther,
	audit.ActionRecoveryKeyConfirm:     kindOther,
	audit.ActionUsersActivityRead:      kindLeftOut,
	// Plans: the action itself has its own row.
	audit.ActionHealthConfirmation:       kindLeftOut,
	audit.ActionCatalogWriteConfirmation: kindLeftOut,
	audit.ActionProgramConfirmation:      kindLeftOut,
	audit.ActionEnvSetWriteConfirmation:  kindLeftOut,
	audit.ActionDomainDeleteConfirmation: kindLeftOut,
	audit.ActionRoutesConfirmation:       kindLeftOut,
	// Written by the server or a host, or a second row of one act.
	audit.ActionHostEnroll:                    kindLeftOut,
	audit.ActionHostAgentUpgradeResult:        kindLeftOut,
	audit.ActionHostPolicyResult:              kindLeftOut,
	audit.ActionCatalogAutoRestart:            kindLeftOut,
	audit.ActionCatalogAutoRollback:           kindLeftOut,
	audit.ActionCatalogAutoGaveUp:             kindLeftOut,
	audit.ActionCatalogAutoLogLimit:           kindLeftOut,
	audit.ActionProjectLogLimit:               kindProjectChanged,
	audit.ActionDatabaseRestored:              kindLeftOut,
	audit.ActionDatabaseMoved:                 kindLeftOut,
	audit.ActionVolumeCopied:                  kindLeftOut,
	audit.ActionDomainLapsed:                  kindLeftOut,
	audit.ActionEnvSetKeyCopyOut:              kindLeftOut,
	audit.ActionRegistryGitHubRefreshRejected: kindLeftOut,
	audit.ActionServiceOwnerConflict:          kindLeftOut,
	audit.ActionServiceOwnerTakeover:          kindLeftOut,
	audit.ActionServiceOwnerRenamed:           kindLeftOut,
	audit.ActionOAuthRegister:                 kindLeftOut,
	audit.ActionOAuthProjectView:              kindLeftOut,
	audit.ActionOAuthRefreshReuse:             kindLeftOut,
	audit.ActionConsoleCSRFDenied:             kindLeftOut,
	audit.ActionMemberPasskeyAdded:            kindLeftOut,
	audit.ActionMemberPasskeyRemoval:          kindLeftOut,
}

// activityKind is the kind of an audit action, or kindLeftOut.
func activityKind(action string) string {
	kind, ok := activityKinds[action]
	if !ok {
		return kindOther
	}
	return kind
}
