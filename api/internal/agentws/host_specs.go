package agentws

import (
	"encoding/json"
	"regexp"
	"unicode"
	"unicode/utf8"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Bounds of hello.specs (agent-protocol v1.39 and v1.41).
const (
	maxSpecText = 128
	maxSpecCPUs = 4096
	maxSpecMHz  = 100_000
)

var (
	specProvider = regexp.MustCompile(`^(aws|gcp|azure|alibaba|other)$`)
	specRegion   = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
)

// storeSpecs keeps the specs of a hello. A hello without them, or with
// something that is not an object, leaves the stored ones alone.
func (h *Hub) storeSpecs(ac *agentConn, raw json.RawMessage) {
	specs, ok := parseSpecs(raw)
	if !ok {
		return
	}
	if err := h.st.SetHostSpecs(ac.parent, ac.hostID, specs); err != nil {
		h.log.Error("specs update failed", "host_id", ac.hostID.String())
	}
}

// parseSpecs reads each field on its own: a bad one becomes nil and the rest
// stay. Unknown keys are ignored.
func parseSpecs(raw json.RawMessage) (store.HostSpecs, bool) {
	var all map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &all) != nil || all == nil {
		return store.HostSpecs{}, false
	}
	return store.HostSpecs{
		Machine:     specText(all["machine"]),
		CPUModel:    specText(all["cpu_model"]),
		CPUs:        specNumber(all["cpus"], maxSpecCPUs),
		CPUMHz:      specNumber(all["cpu_mhz"], maxSpecMHz),
		MemoryBytes: specNumber[int64](all["memory_bytes"], 1<<62),
		OSName:      specText(all["os_name"]),
		Kernel:      specText(all["kernel"]),
		Provider:    specCode(all["provider"], specProvider),
		Region:      specCode(all["region"], specRegion),
	}, true
}

func specText(raw json.RawMessage) *string {
	var s *string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil || s == nil {
		return nil
	}
	if *s == "" || utf8.RuneCountInString(*s) > maxSpecText {
		return nil
	}
	for _, r := range *s {
		if !unicode.IsPrint(r) || r == utf8.RuneError {
			return nil
		}
	}
	return s
}

// specCode is a text of exactly this form.
func specCode(raw json.RawMessage, form *regexp.Regexp) *string {
	s := specText(raw)
	if s == nil || !form.MatchString(*s) {
		return nil
	}
	return s
}

// specNumber is a whole number from 1 to limit.
func specNumber[N int | int64](raw json.RawMessage, limit N) *N {
	var n *N
	if len(raw) == 0 || json.Unmarshal(raw, &n) != nil || n == nil || *n < 1 || *n > limit {
		return nil
	}
	return n
}
