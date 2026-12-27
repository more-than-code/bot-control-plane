package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

const queryMetricsSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["host_id", "metric"],
  "properties": {
    "host_id": {"type": "string", "format": "uuid"},
    "metric": {"type": "string", "enum": ["cpu", "mem", "disk", "diskio", "net", "system", "temp"]},
    "from": {"type": "string", "format": "date-time"},
    "to": {"type": "string", "format": "date-time"},
    "step": {"type": "integer", "minimum": 10, "maximum": 3600},
    "path": {"type": "string", "minLength": 1, "maxLength": 1024}
  }
}`

func registerQueryMetrics(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:        "query_metrics",
		Title:       "Query host metrics",
		Description: "Read stored metrics for a host. metric is one of cpu, mem, disk, diskio, net, system, temp. Optional from and to are RFC3339 UTC timestamps (default last 1 hour; span at most 31 days). Optional step is the bucket size in seconds (10–3600); leave it out to get the whole range. A series holds at most 200 points: when the step is too small for the range, you get the newest part, from is where it starts and requested_from is what you asked for. mem has used_percent, used, total and available (bytes). disk is one mount: optional path (default /; an unknown mount gives an empty series). Does not contact the host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(queryMetricsSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			HostID string  `json:"host_id"`
			Metric string  `json:"metric"`
			From   *string `json:"from"`
			To     *string `json:"to"`
			Step   *int    `json:"step"`
			Path   *string `json:"path"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := validateMetrics(in.HostID, in.Metric, in.From, in.To, in.Step); err != nil {
			return badRequest(err)
		}
		if in.Path != nil && (in.Metric != "disk" || *in.Path == "" || len(*in.Path) > 1024 || strings.ContainsAny(*in.Path, "\x00\r\n")) {
			return badRequest(errors.New("path is a disk mount such as /data, for metric disk only"))
		}
		query := url.Values{}
		query.Set("m", in.Metric)
		window := fitMetrics(in.From, in.To, in.Step, time.Now())
		if window.from != "" {
			query.Set("from", window.from)
		}
		if in.To != nil {
			query.Set("to", *in.To)
		}
		if window.step != 0 {
			query.Set("step", strconv.Itoa(window.step))
		}
		if in.Path != nil {
			query.Set("path", *in.Path)
		}
		path := idPath("v1", "hosts", in.HostID, "metrics")
		payload, fail := get(ctx, api, path, query)
		if fail != nil {
			return fail
		}
		summary := summarizeMetrics(in.Metric, payload)
		if window.requestedFrom != "" {
			payload = withField(payload, "requested_from", window.requestedFrom)
			summary += "; only the newest part, from " + window.from + ": use a larger step or an earlier to for the rest"
		}
		return present(payload, summary)
	})
}

// maxMetricSteps keeps a series within maxListItems: buckets start on round
// times, so a range touches one more than it holds, and the API's clock may be
// a moment ahead when to is left out.
const maxMetricSteps = maxListItems - 2

// metricsWindow is what to ask the API for. An empty from or a zero step
// leaves the API's default. requestedFrom is set when from was moved.
type metricsWindow struct {
	from, requestedFrom string
	step                int
}

// fitMetrics picks a step that covers the range within maxListItems points.
// Points past that are cut from the end of the answer, which would lose the
// newest ones (DD zvf2), so a range that does not fit starts later instead.
// from and to are checked by validateMetrics; a range the API refuses is
// passed on as it is.
func fitMetrics(from, to *string, step *int, now time.Time) metricsWindow {
	var w metricsWindow
	if from != nil {
		w.from = *from
	}
	if step != nil {
		w.step = *step
	}
	end := now
	if to != nil {
		end, _ = time.Parse(time.RFC3339, *to)
	}
	start := end.Add(-time.Hour) // the API's default range
	if from != nil {
		start, _ = time.Parse(time.RFC3339, *from)
	}
	span := end.Sub(start)
	if span <= 0 || span > maxMetricSpan {
		return w
	}
	if step == nil {
		perPoint := maxMetricSteps * time.Second
		w.step = min(max(int((span+perPoint-1)/perPoint), 10), 3600)
	}
	if fits := time.Duration(maxMetricSteps*w.step) * time.Second; span > fits {
		w.requestedFrom = start.UTC().Format(time.RFC3339)
		w.from = end.Add(-fits).UTC().Format(time.RFC3339)
	}
	return w
}

// withField adds one string to a JSON object; anything else is returned as it is.
func withField(raw json.RawMessage, key, value string) json.RawMessage {
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil || body == nil {
		return raw
	}
	body[key], _ = json.Marshal(value)
	out, err := json.Marshal(body)
	if err != nil {
		return raw
	}
	return out
}

func validateMetrics(hostID, metric string, from, to *string, step *int) error {
	if err := requireUUID("host_id", hostID); err != nil {
		return err
	}
	if !metricNames[metric] {
		return errors.New("metric must be one of cpu, mem, disk, diskio, net, system, temp")
	}
	fromVal, err := optionalTime("from", from)
	if err != nil {
		return err
	}
	toVal, err := optionalTime("to", to)
	if err != nil {
		return err
	}
	if err := requireSpan(fromVal, toVal, maxMetricSpan); err != nil {
		return err
	}
	if step != nil && (*step < 10 || *step > 3600) {
		return errors.New("step must be between 10 and 3600")
	}
	return nil
}
