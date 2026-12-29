package memstore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/feedback/feedbacktest"
	"github.com/more-than-code/product-kit/server/oauth/connect"
)

// Reports about Deploybot itself (api-v1 v1.115), as db/reports.go. The kit's
// own in-memory stores hold them.

func (m *Mem) FeedbackReports() feedback.FollowUpStore[*feedbacktest.MemTx] {
	return memReports{&m.reports, m}
}

func (m *Mem) FeedbackConnection() connect.Store { return &m.connection }

// reportsWhere is the stored reports that keep accepts. A stored title is
// never empty, so an empty one is a deleted report.
func (m *Mem) reportsWhere(keep func(userID uuid.UUID, r store.SentReport) bool) ([]store.FoundReport, error) {
	var out []store.FoundReport
	for _, row := range m.reports.Rows() {
		userID, err := uuid.Parse(row.UserID)
		if err != nil {
			return nil, err
		}
		r := store.SentReport{
			ID: row.Report.ID, Kind: row.Report.Kind, Title: row.Report.Title, Details: row.Report.Details, Client: row.Report.Client,
			Route: row.Report.Route, AppVersion: row.Report.AppVersion, Source: row.Source, Reference: row.Reference,
			ItemID: row.ItemID, CreatedAt: row.CreatedAt, Deleted: row.Report.Title == "",
		}
		if keep(userID, r) {
			out = append(out, store.FoundReport{SentReport: r, UserID: userID})
		}
	}
	return out, nil
}

func newestReports(found []store.FoundReport, limit int, cursor *store.Cursor) ([]store.FoundReport, *store.Cursor) {
	return pageBy(found, limit, cursor, func(r store.FoundReport) time.Time { return r.CreatedAt },
		func(r store.FoundReport) string { return r.ID }, true)
}

func (m *Mem) GetReport(_ context.Context, userID uuid.UUID, id string) (store.SentReport, error) {
	found, err := m.reportsWhere(func(u uuid.UUID, r store.SentReport) bool { return u == userID && r.ID == id })
	if err != nil {
		return store.SentReport{}, err
	}
	if len(found) == 0 {
		return store.SentReport{}, store.ErrNotFound
	}
	return found[0].SentReport, nil
}

func (m *Mem) ListReports(_ context.Context, userID uuid.UUID, limit int, cursor *store.Cursor) ([]store.SentReport, *store.Cursor, error) {
	found, err := m.reportsWhere(func(u uuid.UUID, r store.SentReport) bool { return u == userID && !r.Deleted })
	if err != nil {
		return nil, nil, err
	}
	page, next := newestReports(found, limit, cursor)
	added := m.reports.Additions()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.SentReport, 0, len(page))
	for _, r := range page {
		for _, a := range added {
			if a.UserID == userID.String() && a.ReportID == r.ID {
				r.Additions = append(r.Additions, store.ReportAddition{Note: a.Note, CreatedAt: a.CreatedAt, Pictures: m.picturesOf(userID, r.ID, a.ID)})
			}
		}
		r.Pictures = m.picturesOf(userID, r.ID, "")
		out = append(out, r.SentReport)
	}
	return out, next, nil
}

func (m *Mem) ReportsByCode(_ context.Context, code string) ([]store.FoundReport, error) {
	found, err := m.reportsWhere(func(_ uuid.UUID, r store.SentReport) bool { return code != "" && r.Reference == code })
	if err != nil {
		return nil, err
	}
	out, _ := newestReports(found, len(found), nil)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range out {
		u := m.users[out[i].UserID]
		out[i].UserName, out[i].UserEmail = u.Name, u.Email
	}
	return out, nil
}
