package memstore

import (
	"bytes"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/feedback/feedbacktest"
)

// The small copies of sent pictures (api-v1 v1.136), as db/report_pictures.go.

type reportPicture struct {
	userID           uuid.UUID
	report, addition string
	store.NewReportPicture
}

// memReports is the kit's store, whose Erase also drops the report's pictures.
type memReports struct {
	*feedbacktest.MemStore
	m *Mem
}

func (s memReports) Erase(ctx context.Context, tx *feedbacktest.MemTx, userID, reportID string) error {
	if err := s.MemStore.Erase(ctx, tx, userID, reportID); err != nil {
		return err
	}
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	s.m.dropPictures(time.Now().UTC(), func(p reportPicture) bool { return p.userID.String() == userID && p.report == reportID })
	return nil
}

func (m *Mem) dropPictures(since time.Time, drop func(reportPicture) bool) {
	m.reportPictures = slices.DeleteFunc(m.reportPictures, func(p reportPicture) bool {
		if !drop(p) {
			return false
		}
		m.fileToDelete(p.ID, since)
		return true
	})
}

func (m *Mem) fileToDelete(id uuid.UUID, since time.Time) {
	if m.filesToDelete == nil {
		m.filesToDelete = map[uuid.UUID]time.Time{}
	}
	if _, listed := m.filesToDelete[id]; !listed {
		m.filesToDelete[id] = since
	}
}

func (m *Mem) picturesOf(userID uuid.UUID, report, addition string) []uuid.UUID {
	var out []uuid.UUID
	for _, p := range m.reportPictures {
		if p.userID == userID && p.report == report && p.addition == addition {
			out = append(out, p.ID)
		}
	}
	return out
}

func (m *Mem) SaveReportPictures(ctx context.Context, userID uuid.UUID, reportID, additionID string, pictures []store.NewReportPicture, limits store.ReportPictureLimits, _ time.Time) error {
	report, err := m.GetReport(ctx, userID, reportID)
	known := err == nil && !report.Deleted
	if additionID != "" {
		added := false
		for _, a := range m.reports.Additions() {
			added = added || a.UserID == userID.String() && a.ReportID == reportID && a.ID == additionID
		}
		known = known && added
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !known || len(m.picturesOf(userID, reportID, additionID)) > 0 {
		return store.ErrPicturesKept
	}
	var person, all int64
	for _, p := range m.reportPictures {
		all += int64(p.Size)
		if p.userID == userID {
			person += int64(p.Size)
		}
	}
	for _, p := range pictures {
		person, all = person+int64(p.Size), all+int64(p.Size)
	}
	switch {
	case person > limits.Person:
		return store.ErrPicturesPersonFull
	case all > limits.All:
		return store.ErrPicturesFull
	}
	for _, p := range pictures {
		m.reportPictures = append(m.reportPictures, reportPicture{userID, reportID, additionID, p})
	}
	return nil
}

func (m *Mem) ReportPictureKey(_ context.Context, userID uuid.UUID, reportID string, id uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.reportPictures {
		if p.ID == id && p.userID == userID && p.report == reportID {
			return p.FileKey, nil
		}
	}
	return "", store.ErrNotFound
}

func (m *Mem) DropReportPicture(_ context.Context, id uuid.UUID, since time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fileToDelete(id, since)
	m.dropPictures(since, func(p reportPicture) bool { return p.ID == id })
	return nil
}

func (m *Mem) FilesToDelete(_ context.Context, now time.Time, limit int) ([]uuid.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []uuid.UUID
	for id, since := range m.filesToDelete {
		if !since.After(now) {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int {
		if c := m.filesToDelete[a].Compare(m.filesToDelete[b]); c != 0 {
			return c
		}
		return bytes.Compare(a[:], b[:])
	})
	return out[:min(limit, len(out))], nil
}

func (m *Mem) FilesDeleted(_ context.Context, ids []uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		delete(m.filesToDelete, id)
	}
	return nil
}
