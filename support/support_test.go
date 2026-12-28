package support

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/more-than-code/product-kit/server/guardrail"
)

func TestAskReadsTheAnswerAndItsCost(t *testing.T) {
	status, sent := http.StatusOK, ""
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sent = string(raw)
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"private detail"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":70,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"yes"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":4}}`,
			`{"type":"message_stop"}`,
		} {
			kind, _, _ := strings.Cut(strings.TrimPrefix(e, `{"type":"`), `"`)
			_, _ = io.WriteString(w, "event: "+kind+"\ndata: "+e+"\n\n")
		}
	}))
	defer web.Close()
	client := sdk.NewClient(option.WithoutEnvironmentDefaults(), option.WithAPIKey("test"), option.WithBaseURL(web.URL), option.WithMaxRetries(0))
	ask := Ask(client, "claude-haiku-5-5")
	a, err := ask(t.Context(), guardrail.Question{System: "Judge it.", Text: "the message", MaxTokens: 1024})
	if err != nil || a.Text != "yes" || a.Model != "claude-haiku-5-5" || a.Usage.InputTokens != 70 || a.Usage.OutputTokens != 4 {
		t.Fatalf("%+v %v", a, err)
	}
	if !strings.Contains(sent, "Judge it.") || !strings.Contains(sent, "the message") || !strings.Contains(sent, `"max_tokens":1024`) || strings.Contains(sent, `"tools"`) {
		t.Fatal(sent)
	}
	status = http.StatusUnauthorized
	if _, err := ask(t.Context(), guardrail.Question{Text: "x", MaxTokens: 1024}); err == nil || ErrorKind(err) != http.StatusUnauthorized {
		t.Fatalf("%v", ErrorKind(err))
	}
	if ErrorKind(context.DeadlineExceeded) != "deadline" || ErrorKind(errors.New("private")) != "other" {
		t.Fatal("ErrorKind")
	}
}
