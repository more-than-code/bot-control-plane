// Package memstore is the in-memory Store used by handler and WebSocket tests.
// A single mutex makes join-token consumption, invite acceptance, and device consumption atomic.
package memstore

import (
	"cmp"
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/feedback/feedbacktest"
	"github.com/more-than-code/product-kit/server/oauth/connect/connecttest"
	"github.com/more-than-code/product-kit/server/turns"
	"github.com/more-than-code/product-kit/server/usage/usagetest"
)

var dummyHash = make([]byte, 32)

// Mem implements store.Store.
type Mem struct {
	mu sync.Mutex

	users     map[uuid.UUID]store.User
	byEmail   map[string]uuid.UUID
	idents    map[uuid.UUID]store.Identity
	bySubject map[string]uuid.UUID
	// secrets and accountLinks are email accounts (api-v1 v1.84, migration
	// 0051); see accounts.go.
	secrets      map[uuid.UUID]accountSecret
	accountLinks map[string]accountLinkRec

	sessions      map[uuid.UUID]sessionRec
	sessionByHash map[string]uuid.UUID

	oauthClients  map[string]store.OAuthClient
	oauthRequests map[string]store.OAuthRequest
	oauthCodes    map[uuid.UUID]oauthCodeRec
	codeByHash    map[string]uuid.UUID
	oauthGrants   map[uuid.UUID]store.OAuthGrant

	orgs          map[uuid.UUID]store.Org
	orgBySlug     map[string]uuid.UUID
	orgHandles    map[string]orgHandleRec
	orgMembers    map[string]orgMemberRec
	adoptionMails []store.AdoptionMail

	projects map[uuid.UUID]store.Project
	bySlug   map[string]uuid.UUID
	members  map[string]memberRec

	tokens      map[uuid.UUID]tokenRec
	tokenByHash map[string]uuid.UUID

	invites      map[uuid.UUID]inviteRec
	inviteByHash map[string]uuid.UUID

	hosts      map[uuid.UUID]store.Host
	creds      map[uuid.UUID]credRec
	credByHash map[string]uuid.UUID
	access     map[string]store.HostAccess
	// enrolGrant is each host's join-token grant project when the grant
	// was deploy. Only the test seed helpers (PutDeclared, PutDiscovered)
	// read it, through firstDeployProjectLocked.
	enrolGrant map[uuid.UUID]uuid.UUID
	// enrollRequests are api-v1 v1.70 enrol requests, by id, secret hash
	// and user code.
	enrollRequests map[uuid.UUID]store.EnrollRequest
	enrollByHash   map[string]uuid.UUID
	enrollByCode   map[string]uuid.UUID

	services map[uuid.UUID]store.Service
	checks   map[uuid.UUID]store.HealthCheck

	batches map[string]time.Time
	samples []store.Sample

	audits    []store.AuditEntry
	nextAudit int64

	devices      map[uuid.UUID]store.Device
	deviceByHash map[string]uuid.UUID
	deviceByCode map[string]uuid.UUID

	entries                   map[uuid.UUID]store.CatalogEntry
	entryByName               map[string]uuid.UUID
	grants                    map[uuid.UUID][]store.CatalogGrant
	confirmations             map[string]confirmationRec
	serviceConfirmations      map[string]serviceConfirmationRec
	catalogWriteConfirmations map[string]catalogWriteConfirmationRec
	envSetConfirmations       map[string]envSetConfirmationRec
	idempotency               map[string]store.IdempotencyRecord

	envSets      map[string]envSetRec
	envValues    map[string][]envValueRec
	registries   map[string]registryRec
	projectFiles map[string]fileRec
	imageDeploys map[uuid.UUID]imageDeployRec
	// deployTasks is the task id and action of a deploy row, keyed by the
	// row id (migration 0034 columns task_id and task_action).
	deployTasks map[uuid.UUID]deployTaskRec
	autoActions map[uuid.UUID]struct{}
	// logChecks are the hosts' checks of the logs' age limit, by accessKey or,
	// for a web server, by the host's id; logTailSince is a deploy row's
	// log_tail_since (api-v1 v1.153, migration 0092).
	logChecks    map[string]store.LogCheck
	logTailSince map[uuid.UUID]time.Time
	// retired holds replaced secret values (api-v1 v1.74, migration 0048).
	retired    []retiredRec
	retiredSeq int
	// valueRequests is keyed by hashKey(id hash); see value_requests.go.
	valueRequests map[string]store.ValueRequest
	// fileRequests is keyed by hashKey(id hash); see file_requests.go.
	fileRequests map[string]store.FileRequest
	// connectRequests is keyed by hashKey(id hash); see connect_requests.go.
	connectRequests map[string]store.ConnectRequest
	// setupRequests is keyed by hashKey(id hash); see setup_requests.go.
	setupRequests map[string]store.SetupRequest
	// removalRequests is keyed by hashKey(id hash); see removal_requests.go.
	removalRequests map[string]store.RemovalRequest
	// unlockRequests is keyed by hashKey(id hash); see protected.go.
	unlockRequests map[string]store.UnlockRequest
	// hostApprovals is keyed by hashKey(id hash); see host_approvals.go.
	hostApprovals map[string]store.HostApprovalRequest
	// copyRequests is keyed by hashKey(id hash); see copy_requests.go.
	copyRequests map[string]store.CopyRequest
	// volumeCopyRequests is keyed by hashKey(id hash), volumeCopies by id; see
	// volume_copies.go. Both are made on first use.
	volumeCopyRequests map[string]store.VolumeCopyRequest
	volumeCopies       map[uuid.UUID]store.VolumeCopy
	// databases is made on first use; see databases.go.
	databases   *databaseState
	relay       *relayState
	ownCommands map[uuid.UUID]store.OwnCommand
	// edge is domains, routes and host edges (api-v1 v1.35); see edge.go.
	edge *edgeData
	// notificationReads is user id → key → read_at (api-v1 v1.37 item 3).
	notificationReads map[uuid.UUID]map[string]time.Time
	// hostUpdateNotices is host id → latest version → noticed_at (migration 0035).
	hostUpdateNotices map[uuid.UUID]map[string]time.Time
	// releaseServed is version → first served (migration 0038).
	releaseServed map[string]time.Time
	// retentionJobs and retentionErr are what RetentionJobs answers (set by tests).
	retentionJobs []store.RetentionJob
	retentionErr  error
	// problems is id → problem (api-v1 v1.41); see problems.go.
	problems map[uuid.UUID]store.Problem
	// problemEmailsOff and problemEmails are api-v1 v1.95; see problem_emails.go.
	problemEmailsOff map[uuid.UUID]bool
	problemEmails    map[problemEmailKey]store.ProblemEmail
	languages        map[uuid.UUID]string       // api-v1 v1.106; see language.go
	avatars          map[uuid.UUID]store.Avatar // api-v1 v1.123; see profile.go
	profileEdits     map[uuid.UUID]profileEdits
	// reports and connection are api-v1 v1.115; see reports.go.
	reports feedbacktest.MemStore
	// reportPictures and filesToDelete are api-v1 v1.136; see report_pictures.go.
	reportPictures []reportPicture
	filesToDelete  map[uuid.UUID]time.Time
	connection     connecttest.MemStore
	// assistant, assistantStops and aiUsage are api-v1 v1.116; see assistant.go.
	assistant        map[assistantKey]*assistantRec
	assistantActions []*store.AssistantAction
	assistantStops   *turns.MemoryStore
	aiUsage          usagetest.MemStore
	serverSettings   map[string]store.SealedSetting // api-v1 v1.118; see server_settings.go
	visitors         visitorState                   // api-v1 v1.133; see visitor_chats.go
	// serverOwner is the row with users.is_owner; see users_list.go.
	serverOwner uuid.UUID
	// listenerDays is app.host_listener_activity.
	listenerDays map[listenerKey]store.ListenerDay
	// hostFiles is host config file versions, applies and status (api-v1
	// v1.44); see host_files.go.
	hostFiles hostFileData
	// agentUpgrades is the agent upgrade rows, oldest first (api-v1
	// v1.48); see agent_upgrades.go.
	agentUpgrades []store.AgentUpgrade
	// alertSettings is host id → stored alert settings (api-v1 v1.49).
	alertSettings map[uuid.UUID]store.HostAlertSettings
	// passkeys and passkeyRemovals are api-v1 v1.81 (migration 0049); see passkeys.go.
	passkeys        map[uuid.UUID]store.Passkey
	passkeyRemovals map[uuid.UUID]store.PasskeyRemoval
}

type sessionRec struct {
	store.Session
	hash []byte
}

type oauthCodeRec struct {
	store.OAuthCode
	hash []byte
}

type memberRec struct {
	ProjectID uuid.UUID
	UserID    uuid.UUID
	Role      string
	AddedBy   uuid.UUID
	CreatedAt time.Time
	Outside   bool
}

type orgMemberRec struct {
	OrgID   uuid.UUID
	UserID  uuid.UUID
	Role    string
	AddedBy uuid.UUID
	AddedAt time.Time
}

type tokenRec struct {
	store.JoinToken
	hash []byte
}

type inviteRec struct {
	store.Invite
	hash []byte
}

type credRec struct {
	store.Credential
}

var _ store.Store = (*Mem)(nil)

func New() *Mem {
	return &Mem{
		assistantStops:            turns.NewMemoryStore(),
		users:                     map[uuid.UUID]store.User{},
		notificationReads:         map[uuid.UUID]map[string]time.Time{},
		hostUpdateNotices:         map[uuid.UUID]map[string]time.Time{},
		releaseServed:             map[string]time.Time{},
		problems:                  map[uuid.UUID]store.Problem{},
		problemEmailsOff:          map[uuid.UUID]bool{},
		problemEmails:             map[problemEmailKey]store.ProblemEmail{},
		languages:                 map[uuid.UUID]string{},
		avatars:                   map[uuid.UUID]store.Avatar{},
		profileEdits:              map[uuid.UUID]profileEdits{},
		listenerDays:              map[listenerKey]store.ListenerDay{},
		alertSettings:             map[uuid.UUID]store.HostAlertSettings{},
		passkeys:                  map[uuid.UUID]store.Passkey{},
		passkeyRemovals:           map[uuid.UUID]store.PasskeyRemoval{},
		byEmail:                   map[string]uuid.UUID{},
		idents:                    map[uuid.UUID]store.Identity{},
		bySubject:                 map[string]uuid.UUID{},
		secrets:                   map[uuid.UUID]accountSecret{},
		accountLinks:              map[string]accountLinkRec{},
		sessions:                  map[uuid.UUID]sessionRec{},
		sessionByHash:             map[string]uuid.UUID{},
		oauthClients:              map[string]store.OAuthClient{},
		oauthRequests:             map[string]store.OAuthRequest{},
		oauthCodes:                map[uuid.UUID]oauthCodeRec{},
		codeByHash:                map[string]uuid.UUID{},
		oauthGrants:               map[uuid.UUID]store.OAuthGrant{},
		orgs:                      map[uuid.UUID]store.Org{},
		orgBySlug:                 map[string]uuid.UUID{},
		orgHandles:                map[string]orgHandleRec{},
		orgMembers:                map[string]orgMemberRec{},
		projects:                  map[uuid.UUID]store.Project{},
		bySlug:                    map[string]uuid.UUID{},
		members:                   map[string]memberRec{},
		tokens:                    map[uuid.UUID]tokenRec{},
		tokenByHash:               map[string]uuid.UUID{},
		invites:                   map[uuid.UUID]inviteRec{},
		inviteByHash:              map[string]uuid.UUID{},
		hosts:                     map[uuid.UUID]store.Host{},
		creds:                     map[uuid.UUID]credRec{},
		credByHash:                map[string]uuid.UUID{},
		access:                    map[string]store.HostAccess{},
		enrolGrant:                map[uuid.UUID]uuid.UUID{},
		enrollRequests:            map[uuid.UUID]store.EnrollRequest{},
		enrollByHash:              map[string]uuid.UUID{},
		enrollByCode:              map[string]uuid.UUID{},
		services:                  map[uuid.UUID]store.Service{},
		checks:                    map[uuid.UUID]store.HealthCheck{},
		batches:                   map[string]time.Time{},
		devices:                   map[uuid.UUID]store.Device{},
		deviceByHash:              map[string]uuid.UUID{},
		deviceByCode:              map[string]uuid.UUID{},
		entries:                   map[uuid.UUID]store.CatalogEntry{},
		entryByName:               map[string]uuid.UUID{},
		grants:                    map[uuid.UUID][]store.CatalogGrant{},
		confirmations:             map[string]confirmationRec{},
		serviceConfirmations:      map[string]serviceConfirmationRec{},
		catalogWriteConfirmations: map[string]catalogWriteConfirmationRec{},
		envSetConfirmations:       map[string]envSetConfirmationRec{},
		idempotency:               map[string]store.IdempotencyRecord{},
		envSets:                   map[string]envSetRec{},
		envValues:                 map[string][]envValueRec{},
		registries:                map[string]registryRec{},
		projectFiles:              map[string]fileRec{},
		imageDeploys:              map[uuid.UUID]imageDeployRec{},
		deployTasks:               map[uuid.UUID]deployTaskRec{},
		autoActions:               map[uuid.UUID]struct{}{},
	}
}

// UserCount is for tests that must show a rejected sign-in created nobody.
func (m *Mem) UserCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.users)
}

func hashKey(h []byte) string { return hex.EncodeToString(h) }

func memberKey(project, user uuid.UUID) string {
	return project.String() + "/" + user.String()
}

func subjectKey(provider, subject string) string { return provider + "/" + subject }

func cloneBytes(b []byte) []byte { return append([]byte(nil), b...) }

func (m *Mem) GetUser(_ context.Context, id uuid.UUID) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (m *Mem) UserByEmail(_ context.Context, email string) (store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byEmail[email]
	if !ok || !m.secrets[id].verified {
		return store.User{}, store.ErrNotFound
	}
	return m.users[id], nil
}

func (m *Mem) ListIdentities(_ context.Context, userID uuid.UUID) ([]store.Identity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.Identity
	for _, ident := range m.idents {
		if ident.UserID == userID {
			out = append(out, ident)
		}
	}
	slices.SortFunc(out, func(a, b store.Identity) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID.String(), b.ID.String()))
	})
	if out == nil {
		out = []store.Identity{}
	}
	return out, nil
}

func (m *Mem) CreateSession(_ context.Context, userID uuid.UUID, tokenHash []byte, kind string, expiresAt, at time.Time) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[userID]; !ok {
		return store.Session{}, store.ErrNotFound
	}
	sess := store.Session{
		ID:         uuid.New(),
		UserID:     userID,
		Kind:       kind,
		CreatedAt:  at,
		ExpiresAt:  expiresAt,
		LastSeenAt: at,
	}
	m.sessions[sess.ID] = sessionRec{Session: sess, hash: cloneBytes(tokenHash)}
	m.sessionByHash[hashKey(tokenHash)] = sess.ID
	return sess, nil
}

func (m *Mem) GetSession(_ context.Context, tokenHash []byte, now time.Time) (store.Session, store.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.sessionByHash[hashKey(tokenHash)]
	if !ok {
		secret.Equal(tokenHash, dummyHash)
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	rec := m.sessions[id]
	if !secret.Equal(tokenHash, rec.hash) || !now.Before(rec.ExpiresAt) {
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	user := m.users[rec.UserID]
	if user.DisabledAt != nil || grantRevoked(m, rec.Session) {
		return store.Session{}, store.User{}, store.ErrUnauthorized
	}
	return cloneSession(rec.Session), user, nil
}

func grantRevoked(m *Mem, sess store.Session) bool {
	if sess.GrantID == nil {
		return false
	}
	g, ok := m.oauthGrants[*sess.GrantID]
	return !ok || g.RevokedAt != nil
}

func cloneSession(s store.Session) store.Session {
	if s.GrantID != nil {
		id := *s.GrantID
		s.GrantID = &id
	}
	if s.CodeID != nil {
		id := *s.CodeID
		s.CodeID = &id
	}
	if s.ProjectID != nil {
		id := *s.ProjectID
		s.ProjectID = &id
	}
	if s.RotatedAt != nil {
		t := *s.RotatedAt
		s.RotatedAt = &t
	}
	return s
}

func (m *Mem) DeleteSession(_ context.Context, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.sessions[id]
	if !ok {
		return nil
	}
	delete(m.sessionByHash, hashKey(rec.hash))
	delete(m.sessions, id)
	return nil
}

func (m *Mem) SessionLives(_ context.Context, id uuid.UUID, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.sessions[id]
	return ok && now.Before(rec.ExpiresAt) && m.users[rec.UserID].DisabledAt == nil, nil
}

func (m *Mem) TouchSession(_ context.Context, id uuid.UUID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.sessions[id]
	if !ok {
		return store.ErrNotFound
	}
	rec.LastSeenAt = at
	m.sessions[id] = rec
	return nil
}
