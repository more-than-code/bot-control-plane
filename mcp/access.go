package mcp

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/more-than-code/product-kit/server/httpx"
)

// accessPeekLimit bounds how much of the body the access log keeps to name
// the JSON-RPC method. A larger body is served as usual; its method is not
// logged.
const accessPeekLimit = 64 << 10

// rpcMethodName is the shape of a logged JSON-RPC method: up to four
// slash-separated words of letters and underscores (for example tools/call,
// subscriptions/listen, notifications/roots/list_changed). Anything else is
// "other", so a client cannot write free text into the log. A shape, not a
// fixed list, so methods from newer protocol versions stay visible.
var rpcMethodName = regexp.MustCompile(`^[a-z][A-Za-z_]{0,31}(/[a-z][A-Za-z_]{0,31}){0,3}$`)

// toolName is the shape of a logged tool name; anything else is "other".
var toolName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)

// withAccessLog logs one line per /mcp request through the kit's
// httpx.AccessLog (method, route, status, ms), adding the JSON-RPC method (and
// tool name for tools/call) and whether the client went away before the
// handler finished. It never logs headers, tokens, ids or arguments.
//
// The body is not read here. A capturing reader keeps a copy of what the
// handler itself reads, so a request refused by the Host or token check is
// never read, and its line has no rpc.
func withAccessLog(logger *slog.Logger, next http.Handler) http.Handler {
	logged := httpx.AccessLog(logger, httpx.LogOptions{Fields: accessFields})(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Body != nil {
			r.Body = &captureBody{ReadCloser: r.Body}
		}
		logged.ServeHTTP(w, r)
	})
}

// accessFields adds Deploybot's own fields after the kit's fixed ones.
func accessFields(r *http.Request, _ *httpx.Recorder) []slog.Attr {
	var attrs []slog.Attr
	if body, ok := r.Body.(*captureBody); ok && body.complete() {
		rpc, tool := rpcMethod(body.buf.Bytes())
		attrs = append(attrs, slog.String("rpc", rpc))
		if tool != "" {
			attrs = append(attrs, slog.String("tool", tool))
		}
	}
	if r.Context().Err() != nil {
		attrs = append(attrs, slog.Bool("client_closed", true))
	}
	return attrs
}

// rpcMethod returns the JSON-RPC method and, for tools/call, the tool name.
func rpcMethod(body []byte) (string, string) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		return "batch", ""
	}
	var msg struct {
		Method *string          `json:"method"`
		Params json.RawMessage  `json:"params"`
		Result *json.RawMessage `json:"result"`
		Error  *json.RawMessage `json:"error"`
	}
	if json.Unmarshal(trimmed, &msg) != nil {
		return "other", ""
	}
	if msg.Method == nil {
		if msg.Result != nil || msg.Error != nil {
			return "response", ""
		}
		return "other", ""
	}
	if !rpcMethodName.MatchString(*msg.Method) {
		return "other", ""
	}
	if *msg.Method != "tools/call" {
		return *msg.Method, ""
	}
	var params struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(msg.Params, &params) != nil || !toolName.MatchString(params.Name) {
		return "tools/call", "other"
	}
	return "tools/call", params.Name
}

// captureBody copies up to accessPeekLimit bytes of what the handler reads.
type captureBody struct {
	io.ReadCloser
	buf  bytes.Buffer
	over bool
	eof  bool
}

func (b *captureBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if room := accessPeekLimit - b.buf.Len(); n > room {
		b.buf.Write(p[:room])
		b.over = true
	} else {
		b.buf.Write(p[:n])
	}
	if err == io.EOF {
		b.eof = true
	}
	return n, err
}

// complete reports whether the handler read the whole body within the limit.
func (b *captureBody) complete() bool { return b.eof && !b.over }
