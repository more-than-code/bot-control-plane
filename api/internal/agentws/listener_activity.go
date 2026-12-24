package agentws

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// maxListenerActivity is the frame's cap (agent-protocol v1.37 item 1).
const maxListenerActivity = 500

// edgeAskEvery is how often an unchanged service report still asks for an edge
// sync: the 5 minutes at which agents before v1.37 reported, less some slack.
const edgeAskEvery = 270 * time.Second

// Listener is one listening port of a host's latest report: a look at its
// connections when Measured. ListensOn is "loopback", "all" or "" when the
// agent did not say.
type Listener struct {
	store.ListenerLook
	ListensOn string
	Measured  bool
}

// listenerActivity takes listener_activity of a services frame: it keeps the
// report on the connection and adds the measured ports' looks to the day. An
// element that is not usable is dropped, and so is a port's second one.
func (h *Hub) listenerActivity(ac *agentConn, raw json.RawMessage) {
	var items []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &items) != nil {
		return
	}
	ports := map[int]Listener{}
	looks := []store.ListenerLook{}
	for _, item := range items[:min(len(items), maxListenerActivity)] {
		var e struct {
			Port      int    `json:"port"`
			ListensOn string `json:"listens_on"`
			Measured  bool   `json:"measured"`
			Local     *bool  `json:"local"`
			Private   *bool  `json:"private"`
			Public    *bool  `json:"public"`
		}
		if json.Unmarshal(item, &e) != nil || e.Port < 1 || e.Port > 65535 {
			continue
		}
		if _, twice := ports[e.Port]; twice || e.Measured && (e.Local == nil || e.Private == nil || e.Public == nil) {
			continue
		}
		l := Listener{ListenerLook: store.ListenerLook{Port: e.Port}, Measured: e.Measured}
		if e.ListensOn == "loopback" || e.ListensOn == "all" {
			l.ListensOn = e.ListensOn
		}
		if e.Measured {
			l.Local, l.Private, l.Public = *e.Local, *e.Private, *e.Public
			looks = append(looks, l.ListenerLook)
		}
		ports[e.Port] = l
	}
	h.mu.Lock()
	ac.listeners = ports
	h.mu.Unlock()
	if err := h.st.AddListenerLooks(ac.parent, ac.hostID, looks, h.now()); err != nil {
		h.log.Error("listener activity failed", "host_id", ac.hostID.String())
	}
}

// Listeners is the host's latest report by port, nil before the connection's
// first one. The caller does not change it.
func (h *Hub) Listeners(hostID uuid.UUID) map[int]Listener {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ac := h.conns[hostID]; ac != nil {
		return ac.listeners
	}
	return nil
}
