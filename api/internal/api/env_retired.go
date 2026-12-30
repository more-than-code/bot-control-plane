package api

import (
	"context"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

// retiredForms are the redaction forms of the secret values replaced or
// removed while a running copy of the entry may still hold them (api-v1
// v1.74).
// failed is errDecrypt when a row does not open or cannot be read, and a
// keysDown error when none can be opened, so callers that fail closed withhold
// as for a current value.
func (s *Server) retiredForms(ctx context.Context, projectID, entryID uuid.UUID) (forms []secretForm, failed error) {
	if entryID == uuid.Nil {
		return nil, nil
	}
	rows, err := s.Store.ListLiveRetired(ctx, projectID, entryID)
	if err != nil {
		return nil, errDecrypt
	}
	if len(rows) == 0 {
		return nil, nil
	}
	var values []string
	for _, r := range rows {
		plain, err := s.openText(ctx, seal.EnvAAD(projectID.String(), r.SetName, r.Key), r.Nonce, r.Ciphertext, r.KeyVersion)
		if err != nil {
			failed = worse(failed, err)
			continue
		}
		values = append(values, plain)
	}
	return envSecretForms(values), failed
}

// pruneRetired forgets retired values no running copy still holds, after a
// successful deploy or rollback in the project (api-v1 v1.74). A failure
// only delays pruning; the hourly sweep tries again.
func (s *Server) pruneRetired(ctx context.Context, projectID *uuid.UUID) {
	if _, err := s.Store.PruneRetired(ctx, projectID); err != nil {
		s.logger().Warn("could not prune retired values")
	}
}
