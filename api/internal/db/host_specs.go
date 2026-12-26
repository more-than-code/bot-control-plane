package db

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// What a host is made of (api-v1 v1.110, migration 0067).

func (d *DB) SetHostSpecs(ctx context.Context, hostID uuid.UUID, specs store.HostSpecs) error {
	raw, err := json.Marshal(specs)
	if err != nil {
		return err
	}
	tag, err := d.pool.Exec(ctx, `UPDATE app.hosts SET specs = $2::jsonb WHERE id = $1::uuid`, hostID.String(), raw)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func decodeHostSpecs(raw []byte) (*store.HostSpecs, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var specs store.HostSpecs
	if err := json.Unmarshal(raw, &specs); err != nil {
		return nil, err
	}
	return &specs, nil
}
