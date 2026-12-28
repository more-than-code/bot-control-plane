package memstore

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// How far each user got (api-v1 v1.113), as db/user_activity.go.

func earliest(at *time.Time, t time.Time) *time.Time {
	if at == nil || t.Before(*at) {
		return &t
	}
	return at
}

func (m *Mem) deployFailedLocked(d store.ImageDeploy, userID uuid.UUID) bool {
	return d.By != nil && *d.By == userID && !d.InFlight && d.Outcome != "succeeded" && d.Outcome != "unchanged" &&
		m.deployTasks[d.ID].action != "rollback"
}

// adminHostsLocked are the live hosts of the organizations userID owns or
// administers.
func (m *Mem) adminHostsLocked(userID uuid.UUID) []store.Host {
	out := []store.Host{}
	for _, om := range m.orgMembers {
		if om.UserID != userID || !store.OrgAdmin(om.Role) {
			continue
		}
		if _, ok := m.liveOrgLocked(om.OrgID); !ok {
			continue
		}
		for _, h := range m.hosts {
			if h.OrgID == om.OrgID && h.RevokedAt == nil && h.ArchivedAt == nil {
				out = append(out, store.Host{ID: h.ID, AlwaysOn: h.AlwaysOn})
			}
		}
	}
	slices.SortFunc(out, func(a, b store.Host) int { return cmp.Compare(a.ID.String(), b.ID.String()) })
	return out
}

func (m *Mem) progressLocked(u store.ListedUser, since time.Time) store.UserProgress {
	var p store.UserProgress
	var verified, endedWell *time.Time
	refused := map[[2]string]store.RefusedAction{}
	for _, a := range m.audits {
		if a.ActorUserID == nil || *a.ActorUserID != u.ID {
			continue
		}
		if p.LastActionAt == nil || a.At.After(*p.LastActionAt) {
			at := a.At
			p.LastActionAt = &at
		}
		if a.Action == "account.verified" {
			verified = earliest(verified, a.At)
		}
		if a.Decision == "denied" {
			if a.ErrorCode != nil && !a.At.Before(since) {
				key := [2]string{a.Action, *a.ErrorCode}
				r := refused[key]
				r.Action, r.Code = a.Action, *a.ErrorCode
				r.Count++
				if a.At.After(r.LastAt) {
					r.LastAt = a.At
				}
				refused[key] = r
			}
			continue
		}
		switch a.Action {
		case "oauth.authorize", "device.approve":
			p.AgentConnectedAt = earliest(p.AgentConnectedAt, a.At)
		case "host.enroll_request.approve":
			p.HostConnectedAt = earliest(p.HostConnectedAt, a.At)
		case "catalog.create":
			p.ServiceAddedAt = earliest(p.ServiceAddedAt, a.At)
		case "catalog.deploy":
			if a.Result == nil || *a.Result != "succeeded" && *a.Result != "unchanged" {
				continue
			}
			if endedWell == nil || a.At.After(*endedWell) {
				at := a.At
				endedWell = &at
			}
			if *a.Result == "succeeded" {
				p.DeployWorkedAt = earliest(p.DeployWorkedAt, a.At)
				p.DeploysOK++
			}
		}
	}
	p.EmailConfirmedAt = store.EmailConfirmedAt(u, verified)
	for _, g := range m.oauthGrants {
		if g.UserID == u.ID {
			p.AgentConnectedAt = earliest(p.AgentConnectedAt, g.CreatedAt)
		}
	}
	for _, pr := range m.projects {
		if pr.CreatedBy == u.ID {
			p.ProjectMadeAt = earliest(p.ProjectMadeAt, pr.CreatedAt)
		}
	}
	for _, tok := range m.tokens {
		if tok.CreatedBy == u.ID && tok.UsedByHostID != nil && tok.UsedAt != nil {
			p.HostConnectedAt = earliest(p.HostConnectedAt, *tok.UsedAt)
		}
	}
	p.Hosts = len(m.adminHostsLocked(u.ID))
	var last store.ImageDeploy
	for _, d := range m.imageDeploys {
		if !m.deployFailedLocked(d, u.ID) || d.FinishedAt.Before(since) || endedWell != nil && !d.FinishedAt.After(*endedWell) {
			continue
		}
		p.Failed.Count++
		if last.FinishedAt == nil || d.FinishedAt.After(*last.FinishedAt) || d.FinishedAt.Equal(*last.FinishedAt) && d.ID.String() > last.ID.String() {
			last = d
			p.Failed.LastAt, p.Failed.LastOutcome = *d.FinishedAt, d.Outcome
		}
	}
	for _, r := range refused {
		p.Refused = append(p.Refused, r)
	}
	slices.SortFunc(p.Refused, func(a, b store.RefusedAction) int {
		return cmp.Or(cmp.Compare(a.Action, b.Action), cmp.Compare(a.Code, b.Code))
	})
	return p
}

func (m *Mem) UserActivity(_ context.Context, userID uuid.UUID, now, problemsSince, daysSince time.Time) (store.UserActivity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	users := m.listUsersLocked(now)
	i := slices.IndexFunc(users, func(u store.ListedUser) bool { return u.ID == userID })
	if i < 0 {
		return store.UserActivity{}, store.ErrNotFound
	}
	out := store.UserActivity{User: users[i], Agents: []string{}, Hosts: m.adminHostsLocked(userID), Projects: []store.UserProject{}, Days: []store.ActionCount{}}
	out.User.Progress = m.progressLocked(out.User, problemsSince)
	for _, om := range m.orgMembers {
		if _, live := m.liveOrgLocked(om.OrgID); om.UserID == userID && live {
			out.Orgs++
		}
	}
	for _, d := range m.imageDeploys {
		if m.deployFailedLocked(d, userID) {
			out.DeploysFailed++
		}
	}
	m.activityAgentsLocked(&out)
	m.activityProjectsLocked(&out)
	m.activityDaysLocked(&out, daysSince)
	return out, nil
}

func (m *Mem) activityAgentsLocked(out *store.UserActivity) {
	newest := map[string]time.Time{}
	for _, g := range m.oauthGrants {
		if g.UserID != out.User.ID {
			continue
		}
		name := m.oauthClients[g.ClientID].Name
		if at, ok := newest[name]; !ok || g.CreatedAt.After(at) {
			newest[name] = g.CreatedAt
		}
	}
	for name := range newest {
		out.Agents = append(out.Agents, name)
	}
	slices.SortFunc(out.Agents, func(a, b string) int { return cmp.Or(newest[b].Compare(newest[a]), cmp.Compare(a, b)) })
}

func (m *Mem) activityProjectsLocked(out *store.UserActivity) {
	projects := []store.Project{}
	for _, p := range m.projects {
		_, member := m.countedLocked(p.ID, out.User.ID)
		if p.DeletedAt == nil && member || p.DeletedAt != nil && p.CreatedBy == out.User.ID {
			projects = append(projects, p)
		}
	}
	slices.SortFunc(projects, func(a, b store.Project) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID.String(), a.ID.String()))
	})
	for _, p := range projects {
		rec, _ := m.countedLocked(p.ID, out.User.ID)
		row := store.UserProject{Name: p.Name, Org: m.orgs[p.OrgID].Name, Role: rec.Role, MadeAt: p.CreatedAt, Deleted: p.DeletedAt != nil}
		for _, a := range m.access {
			if h := m.hosts[a.HostID]; a.ProjectID == p.ID && h.RevokedAt == nil && h.ArchivedAt == nil {
				row.Hosts++
			}
		}
		for _, e := range m.entries {
			if e.ProjectID == p.ID {
				row.Services++
			}
		}
		out.Services += row.Services
		out.Projects = append(out.Projects, row)
	}
}

func (m *Mem) activityDaysLocked(out *store.UserActivity, since time.Time) {
	type key struct {
		day         time.Time
		action, via string
	}
	days := map[key]store.ActionCount{}
	for _, a := range m.audits {
		if a.ActorUserID == nil || *a.ActorUserID != out.User.ID || a.At.Before(since) {
			continue
		}
		var detail map[string]any
		if json.Unmarshal(a.Detail, &detail) == nil && detail["late"] != nil {
			continue
		}
		k := key{a.At.UTC().Truncate(24 * time.Hour), a.Action, a.Via}
		c := days[k]
		c.Day, c.Action, c.Via = k.day, k.action, k.via
		c.Count++
		if a.Decision == "denied" || a.ErrorCode != nil {
			c.Failed++
		}
		days[k] = c
	}
	for _, c := range days {
		out.Days = append(out.Days, c)
	}
	slices.SortFunc(out.Days, func(a, b store.ActionCount) int {
		return cmp.Or(b.Day.Compare(a.Day), cmp.Compare(a.Action, b.Action), cmp.Compare(a.Via, b.Via))
	})
}
