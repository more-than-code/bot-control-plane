package api

import (
	"context"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

// retiredForms are the redaction forms of the secret values replaced or
// removed while a running copy of the entry may still hold them (api-v1
// v1.74): four bullets for a generated value, the preview for a typed one.
// failed is true when a row does not open or cannot be read, so callers
// that fail closed withhold as for a current value.
func (s *Server) retiredForms(ctx context.Context, projectID, entryID uuid.UUID) (forms []secretForm, failed bool) {
	if entryID == uuid.Nil {
		return nil, false
	}
	rows, err := s.Store.ListLiveRetired(ctx, projectID, entryID)
	if err != nil {
		return nil, true
	}
	if len(rows) == 0 {
		return nil, false
	}
	if s.Secrets == nil {
		return nil, true
	}
	var typed, generated []string
	for _, r := range rows {
		plain, err := s.Secrets.Open(seal.EnvAAD(projectID.String(), r.SetName, r.Key), r.Nonce, r.Ciphertext)
		if err != nil {
			failed = true
			continue
		}
		if r.Generated {
			generated = append(generated, string(plain))
		} else {
			typed = append(typed, string(plain))
		}
	}
	return envSecretForms(typed, generated), failed
}

// pruneRetired forgets retired values no running copy still holds, after a
// successful deploy or rollback in the project (api-v1 v1.74). A failure
// only delays pruning; the hourly sweep tries again.
func (s *Server) pruneRetired(ctx context.Context, projectID *uuid.UUID) {
	if _, err := s.Store.PruneRetired(ctx, projectID); err != nil {
		s.logger().Warn("could not prune retired secret values")
	}
}
