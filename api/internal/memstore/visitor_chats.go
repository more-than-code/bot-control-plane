package memstore

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// What visitors ask (api-v1 v1.133), as db/visitor_chats.go.

type visitorState struct {
	key       []byte
	keyMade   time.Time
	chats     []store.VisitorChat
	summaries []store.VisitorSummary
}

func (m *Mem) VisitorKeyMade(context.Context) (*time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.visitors.key == nil {
		return nil, nil
	}
	at := m.visitors.keyMade
	return &at, nil
}

func (m *Mem) SetVisitorKey(_ context.Context, hash []byte, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.visitors.key, m.visitors.keyMade = cloneBytes(hash), at
	return nil
}

func (m *Mem) RemoveVisitorKey(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	had := m.visitors.key != nil
	m.visitors.key = nil
	return had, nil
}

func (m *Mem) VisitorKeyIs(_ context.Context, hash []byte) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.visitors.key != nil && bytes.Equal(m.visitors.key, hash), nil
}

func (m *Mem) SaveVisitorChat(_ context.Context, hash []byte, c store.VisitorChat, lim store.VisitorLimits) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.visitors.key == nil || !bytes.Equal(m.visitors.key, hash) {
		return store.ErrNotFound
	}
	day, size := 0, c.Size()
	for _, k := range m.visitors.chats {
		if k.ID == c.ID {
			return nil
		}
		if k.Day.Equal(c.Day) {
			day++
		}
		size += k.Size()
	}
	if day >= lim.PerDay || len(m.visitors.chats) >= lim.Chats || size > lim.Bytes {
		return store.ErrConflict
	}
	c.Turns = slices.Clone(c.Turns)
	m.visitors.chats = append(m.visitors.chats, c)
	return nil
}

func (m *Mem) VisitorChatTotals(context.Context) (int, *time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var last *time.Time
	for _, c := range m.visitors.chats {
		if last == nil || c.Day.After(*last) {
			last = &c.Day
		}
	}
	return len(m.visitors.chats), last, nil
}

func (m *Mem) SearchVisitorChats(_ context.Context, q store.VisitorSearch) ([]store.VisitorChat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	order := func(a, b store.VisitorChat) int { return cmp.Or(b.Day.Compare(a.Day), strings.Compare(a.ID, b.ID)) }
	var out []store.VisitorChat
	for _, c := range m.visitors.chats {
		if q.Chat != "" && c.Chat != q.Chat || q.Day != nil && !c.Day.Equal(*q.Day) ||
			q.After != nil && order(c, store.VisitorChat{ID: q.After.ID, Day: q.After.At}) <= 0 {
			continue
		}
		if !slices.ContainsFunc(q.Words, func(word string) bool { return !visitorSaid(c, word) }) {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, order)
	return out[:min(len(out), q.Limit)], nil
}

func visitorSaid(c store.VisitorChat, word string) bool {
	word = strings.ToLower(word)
	for _, t := range c.Turns {
		if strings.Contains(strings.ToLower(t.Question), word) || strings.Contains(strings.ToLower(t.Answer), word) {
			return true
		}
	}
	return false
}

func (m *Mem) DeleteVisitorChat(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.visitors.chats)
	m.visitors.chats = slices.DeleteFunc(m.visitors.chats, func(c store.VisitorChat) bool { return c.ID == id })
	if len(m.visitors.chats) == n {
		return store.ErrNotFound
	}
	return nil
}

func (m *Mem) DeleteVisitorChats(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.visitors.chats, m.visitors.summaries = nil, nil
	return nil
}

// visitorsBetween needs m.mu.
func (m *Mem) visitorsBetween(from, to time.Time) []store.VisitorChat {
	var out []store.VisitorChat
	for _, c := range m.visitors.chats {
		if !c.Day.Before(from) && !c.Day.After(to) {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b store.VisitorChat) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (m *Mem) CountVisitorChats(_ context.Context, from, to time.Time) ([]store.VisitorCount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	by := map[string]store.VisitorCount{}
	for _, c := range m.visitorsBetween(from, to) {
		n := by[c.Chat]
		by[c.Chat] = store.VisitorCount{Chat: c.Chat, Chats: n.Chats + 1, Questions: n.Questions + len(c.Turns), Dropped: n.Dropped + c.Dropped}
	}
	var out []store.VisitorCount
	for _, n := range by {
		out = append(out, n)
	}
	slices.SortFunc(out, func(a, b store.VisitorCount) int { return strings.Compare(a.Chat, b.Chat) })
	return out, nil
}

func (m *Mem) VisitorChatsBetween(_ context.Context, from, to time.Time, maxBytes int) ([]store.VisitorChat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all, size := m.visitorsBetween(from, to), 0
	for i, c := range all {
		if size += c.Size(); maxBytes > 0 && size > maxBytes {
			return all[:i], nil
		}
	}
	return all, nil
}

// visitorWeek is the index of the week's summary, or -1. It needs m.mu.
func (m *Mem) visitorWeek(week time.Time) int {
	return slices.IndexFunc(m.visitors.summaries, func(v store.VisitorSummary) bool { return v.Week.Equal(week) })
}

func (m *Mem) ClaimVisitorSummary(_ context.Context, week, at time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.visitorWeek(week) >= 0 {
		return false, nil
	}
	m.visitors.summaries = append(m.visitors.summaries, store.VisitorSummary{Week: week, StartedAt: at})
	return true, nil
}

func (m *Mem) ReleaseVisitorSummary(_ context.Context, week time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := m.visitorWeek(week); i >= 0 && m.visitors.summaries[i].Result == nil {
		m.visitors.summaries = slices.Delete(m.visitors.summaries, i, i+1)
	}
	return nil
}

func (m *Mem) FinishVisitorSummary(_ context.Context, week time.Time, result json.RawMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.visitorWeek(week)
	if i < 0 {
		return store.ErrNotFound
	}
	m.visitors.summaries[i].Result = cloneBytes(result)
	return nil
}

func (m *Mem) MailVisitorSummary(_ context.Context, week time.Time, at *time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.visitorWeek(week)
	if i < 0 || m.visitors.summaries[i].Result == nil || (m.visitors.summaries[i].MailedAt == nil) != (at != nil) {
		return false, nil
	}
	m.visitors.summaries[i].MailedAt = at
	return true, nil
}

func (m *Mem) ListVisitorSummaries(_ context.Context, limit int) ([]store.VisitorSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.visitors.summaries)
	slices.SortFunc(out, func(a, b store.VisitorSummary) int { return b.Week.Compare(a.Week) })
	return out[:min(len(out), limit)], nil
}

func (m *Mem) PruneVisitorChats(_ context.Context, chats, summaries time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.visitors.chats = slices.DeleteFunc(m.visitors.chats, func(c store.VisitorChat) bool { return !c.Day.After(chats) })
	m.visitors.summaries = slices.DeleteFunc(m.visitors.summaries, func(v store.VisitorSummary) bool { return !v.Week.After(summaries) })
	return nil
}
