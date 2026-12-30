package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The address of a saved database is the person's setting, so an agent's plan
// for an env set leaves it alone: the key a database names, and the keys its
// value takes in with ${KEY}. The person changes them in the console.

const (
	msgAddressKey    = "the address of database %s uses %s; the person changes it in the console"
	msgAddressSet    = "database %s has its address in env set %s; the person deletes it in the console"
	msgAddressClosed = "the address of database %s can't be opened; the person changes it in the console"
)

// agentKeepsAddresses reports whether a plan of an agent leaves the addresses
// of the project's databases as they are, and writes the refusal when not. It
// runs when the plan is made and again when it is confirmed. A key that turns
// secret keeps its value.
func (s *Server) agentKeepsAddresses(w http.ResponseWriter, r *http.Request, projectID uuid.UUID, set string, plan envChangePlanBody) bool {
	var changed []string
	for key := range plan.Set {
		changed = append(changed, key)
	}
	for _, k := range plan.Add {
		changed = append(changed, k.Key)
	}
	changed = append(changed, plan.Remove...)
	slices.Sort(changed)
	if len(changed) == 0 && plan.Action != envChangeDelete {
		return true
	}
	dbs, err := s.Store.ListDatabases(r.Context(), projectID)
	if err != nil {
		s.fail(w, err)
		return false
	}
	var mats []store.EnvMaterial
	read := false
	for _, db := range dbs {
		for _, ref := range [][2]string{{db.URLSet, db.URLKey}, {db.ReadURLSet, db.ReadURLKey}} {
			if ref[0] != set {
				continue
			}
			if plan.Action == envChangeDelete {
				writeCode(w, "conflict", fmt.Sprintf(msgAddressSet, db.Name, set))
				return false
			}
			if !read {
				mats, err = s.Store.ListEnvMaterial(r.Context(), projectID, set)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					s.fail(w, err)
					return false
				}
				read = true
			}
			parts := []string{ref[1]}
			if i := slices.IndexFunc(mats, func(m store.EnvMaterial) bool { return m.Key == ref[1] && !m.NeedsValue }); i >= 0 {
				value, err := s.openEnv(r.Context(), projectID, set, mats[i])
				if keysDown(err) != "" {
					s.secretWriteErr(w, err)
					return false
				}
				if err != nil {
					writeCode(w, "conflict", fmt.Sprintf(msgAddressClosed, db.Name))
					return false
				}
				parts = append(parts, catalog.RefNames(value)...)
			}
			for _, key := range changed {
				if slices.Contains(parts, key) {
					writeCode(w, "conflict", fmt.Sprintf(msgAddressKey, db.Name, key))
					return false
				}
			}
		}
	}
	return true
}
