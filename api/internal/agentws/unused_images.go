package agentws

import (
	"context"
	"encoding/json"
	"regexp"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Limits of the two tasks (agent-protocol v1.38). The remove budget covers
// the helper's own 55 s limit.
const (
	unusedImageListTimeoutSec   = 45
	unusedImageRemoveTimeoutSec = 60
	maxUnusedImages             = 200
	maxUnusedImageRefs          = 5
	// MaxImageCleanup is the most images one request deletes.
	MaxImageCleanup = 50
)

// CleanupDenied is the agent's refusal when runner.toml does not let images
// be deleted.
const CleanupDenied = "policy_denied"

// Results of one image in a cleanup.
const (
	ImageRemoved = "removed"
	ImageInUse   = "in_use"
	ImageRefused = "refused"
	ImageMissing = "missing"
	ImageFailed  = "failed"
)

var imageIDRe = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// ValidImageID reports a full image id, the only text a cleanup sends.
func ValidImageID(s string) bool { return imageIDRe.MatchString(s) }

// UnusedImage is one image no container was created from. Pullable is true
// only when Docker shows that the image came from a registry.
type UnusedImage struct {
	ID       string
	Refs     []string
	Size     *int64
	Created  *time.Time
	Pullable bool
}

// UnusedImageList is the unused_image_list answer. More is true when the
// host has further images past the list's limit.
type UnusedImageList struct {
	Images []UnusedImage
	More   bool
}

// ImageResult is what happened to one image of a cleanup.
type ImageResult struct {
	ID     string `json:"id"`
	Result string `json:"result"`
}

// UnusedImages asks a live host for the images no container was created from.
// A failure is a *CallError, as DockerUsage's.
func (h *Hub) UnusedImages(ctx context.Context, host store.Host) (UnusedImageList, error) {
	res, err := h.live(ctx, host, "unused_image_list", nil, map[string]any{}, unusedImageListTimeoutSec)
	if err != nil {
		return UnusedImageList{}, dockerCallError(err)
	}
	return parseUnusedImages(res.Payload)
}

// RemoveImages asks a live host to delete images by id, never forced. The
// results are in the order asked. A failure is a *CallError, as DockerUsage's.
func (h *Hub) RemoveImages(ctx context.Context, host store.Host, ids []string) ([]ImageResult, error) {
	res, err := h.live(ctx, host, "unused_image_remove", nil, map[string]any{"ids": ids}, unusedImageRemoveTimeoutSec)
	if err != nil {
		return nil, dockerCallError(err)
	}
	return parseImageResults(res.Payload, ids)
}

func badDockerAnswer() error {
	return &CallError{Code: "bad_gateway", Msg: "bad answer", Agent: DockerUsageBadAnswer}
}

// parseUnusedImages reads each image on its own: one that is not as the
// protocol says is dropped, the rest stay.
func parseUnusedImages(raw json.RawMessage) (UnusedImageList, error) {
	var top struct {
		Outcome string            `json:"outcome"`
		Images  []json.RawMessage `json:"images"`
		More    bool              `json:"more"`
	}
	if json.Unmarshal(raw, &top) != nil || top.Outcome != "ok" || top.Images == nil {
		return UnusedImageList{}, badDockerAnswer()
	}
	out := UnusedImageList{Images: []UnusedImage{}, More: top.More || len(top.Images) > maxUnusedImages}
	type wire struct {
		ID       string     `json:"id"`
		Refs     []string   `json:"refs"`
		Size     *int64     `json:"size"`
		Created  *time.Time `json:"created"`
		Pullable bool       `json:"pullable"`
	}
	seen := map[string]bool{}
	for _, w := range entries(top.Images[:min(len(top.Images), maxUnusedImages)], func(w wire) wire { return w }) {
		if !ValidImageID(w.ID) || seen[w.ID] {
			continue
		}
		seen[w.ID] = true
		refs := []string{}
		for _, ref := range w.Refs[:min(len(w.Refs), maxUnusedImageRefs)] {
			if ref = capString(ref); ref != "" {
				refs = append(refs, ref)
			}
		}
		out.Images = append(out.Images, UnusedImage{ID: w.ID, Refs: refs, Size: sizeOrNil(w.Size), Created: w.Created, Pullable: w.Pullable})
	}
	return out, nil
}

// parseImageResults wants one known result for each id asked, in order.
func parseImageResults(raw json.RawMessage, ids []string) ([]ImageResult, error) {
	var top struct {
		Outcome string        `json:"outcome"`
		Results []ImageResult `json:"results"`
	}
	if json.Unmarshal(raw, &top) != nil || top.Outcome != "ok" || len(top.Results) != len(ids) {
		return nil, badDockerAnswer()
	}
	for i, r := range top.Results {
		if r.ID != ids[i] {
			return nil, badDockerAnswer()
		}
		switch r.Result {
		case ImageRemoved, ImageInUse, ImageRefused, ImageMissing, ImageFailed:
		default:
			return nil, badDockerAnswer()
		}
	}
	return top.Results, nil
}
