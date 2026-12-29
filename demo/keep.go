package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/visitorchat"
)

// Both chats are kept for a while, to learn what visitors ask
// (docs/spec-visitor-questions.md). The kit's Keeper holds an ended chat for a
// random time, cleans it and hands it to the API here, with a key that can do
// only that. Without the key nothing is kept and the pages say so.

const (
	keepDays  = 30 // the API deletes them; the pages say it
	keepEvery = 3 * time.Minute
	keepCall  = 15 * time.Second
	keepClose = 3 * time.Second
	keepPath  = "/v1/visitor-chats"
)

type handover struct {
	keeper *visitorchat.Keeper
	url    string
	key    string
	client *http.Client
	log    *slog.Logger

	budget *guardrail.Budget // of both chats, once they are made (use)
	own    int64             // its amount by this server's own setting
}

// newHandover is nil without the key. It keeps nothing until the API has said
// that it takes chats (watch).
func newHandover(cfg config, log *slog.Logger) (*handover, error) {
	if cfg.keepKey == "" {
		return nil, nil
	}
	clean, err := support.PrivateText()
	if err != nil {
		return nil, err
	}
	h := &handover{url: cfg.APIOrigin + keepPath, key: cfg.keepKey, log: log, client: &http.Client{
		Timeout: keepCall,
		// A redirect would hand the key and the chat to its target.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	h.keeper, err = visitorchat.NewKeeper(visitorchat.KeepConfig{
		Save: h.save, Clean: clean, Days: keepDays, Languages: []string{"en", "zh-CN", "zh-TW"}, Log: log,
	})
	return h, err
}

// chats is the Keeper for the chats' settings; none without the key.
func (h *handover) chats() *visitorchat.Keeper {
	if h == nil {
		return nil
	}
	return h.keeper
}

func (h *handover) save(ctx context.Context, kept visitorchat.Kept) error {
	body, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	status, err := h.call(ctx, http.MethodPost, h.url, body)
	switch {
	case err != nil:
		return err
	case status == http.StatusNotFound: // the key was removed
		h.set(false)
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("the API answered %d", status)
	}
	return nil
}

func (h *handover) call(ctx context.Context, method, url string, body []byte) (int, error) {
	status, _, err := h.exchange(ctx, method, url, body)
	return status, err
}

// exchange is call with the answer's body, at most its first 4 KB.
func (h *handover) exchange(ctx context.Context, method, url string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+h.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := h.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10)) // one cut short does not parse
	return res.StatusCode, answer, nil
}

// look asks the API whether chats are kept. Only its yes turns the keeping on
// and only its no turns it off; any other answer changes nothing.
func (h *handover) look(ctx context.Context) {
	status, err := h.call(ctx, http.MethodGet, h.url+"/open", nil)
	switch {
	case err == nil && status == http.StatusNoContent:
		h.set(true)
	case err == nil && status == http.StatusNotFound:
		h.set(false)
	case ctx.Err() == nil:
		h.log.Warn("could not ask whether visitors' chats are kept", "status", status)
	}
}

func (h *handover) set(on bool) {
	if h.keeper.On() != on {
		h.keeper.Switch(on)
		h.log.Info("keeping visitors' chats", "on", on)
	}
}

// watch looks now and every few minutes until ctx ends.
func (h *handover) watch(ctx context.Context) {
	if h == nil {
		return
	}
	tick := time.NewTicker(keepEvery)
	defer tick.Stop()
	for {
		h.look(ctx)
		h.spending(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// close hands over what waits, once the server takes no more requests.
func (h *handover) close() {
	if h == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), keepClose)
	defer cancel()
	if err := h.keeper.Close(ctx); err != nil {
		h.log.Warn("some visitors' chats were not handed over at the stop")
	}
}
