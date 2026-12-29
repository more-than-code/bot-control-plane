package demo

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/more-than-code/product-kit/server/visitorchat"
)

const testKeepKey = "dbvc_test-only"

// keepAPI stands in for the API's hand-over routes.
type keepAPI struct {
	mu     sync.Mutex
	status int // of every answer
	kept   []visitorchat.Kept
	asked  []string
}

func newKeepAPI(t *testing.T) (*keepAPI, *handover) {
	t.Helper()
	k := &keepAPI{status: http.StatusNoContent}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.asked = append(k.asked, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer "+testKeepKey {
			t.Error("a call without the key")
		}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 && k.status == http.StatusNoContent {
			var kept visitorchat.Kept
			if err := json.Unmarshal(raw, &kept); err != nil {
				t.Error(err)
			}
			k.kept = append(k.kept, kept)
		}
		if k.status == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(k.status)
	}))
	t.Cleanup(web.Close)
	h, err := newHandover(config{keepKey: testKeepKey, APIOrigin: web.URL}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return k, h
}

func (k *keepAPI) answer(status int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.status = status
}

func TestNothingIsKeptWithoutTheKey(t *testing.T) {
	h, err := newHandover(testConfig(), quiet)
	if h != nil || err != nil || h.chats() != nil {
		t.Fatalf("%v %v", h, err)
	}
	h.watch(t.Context()) // returns at once
	h.close()
	_, me := newTalk(t, &script{})
	if r := me.do("GET", "/demo/chat/conversation", "", nil); r.status != 200 || r.body["keep"] != "off" {
		t.Fatalf("%d %v", r.status, r.body)
	}
}

func TestOnlyTheAPITurnsTheKeepingOnAndOff(t *testing.T) {
	k, h := newKeepAPI(t)
	for _, step := range []struct {
		status int
		on     bool
	}{{500, false}, {302, false}, {401, false}, {204, true}, {503, true}, {302, true}, {404, false}, {204, true}} {
		k.answer(step.status)
		h.look(t.Context())
		if h.chats().On() != step.on {
			t.Fatalf("after %d it is on: %v", step.status, h.chats().On())
		}
	}
	k.answer(404)
	if err := h.save(t.Context(), visitorchat.Kept{ID: "X"}); err == nil || h.chats().On() {
		t.Fatalf("a hand-over that was refused: %v", err)
	}
	if slices.Contains(k.asked, "GET /elsewhere") {
		t.Error("a redirect was followed")
	}
}

func TestAnEndedChatIsHandedOverCleaned(t *testing.T) {
	k, h := newKeepAPI(t)
	h.look(t.Context())
	s := &script{}
	a := newChatApp(t, fastTiming, chatParts{ask: ask("yes"), model: s.model, keep: h.chats()}, withChat)
	a.ready()
	visit := func(address string, says ...string) *visitor {
		me := &visitor{a: a, address: address}
		want(t, me.join(), 200, "")
		for _, extra := range says {
			want(t, me.do("POST", "/demo/chat", `{"turn_id":"`+nextTurn()+`","text":"My mail is ada@example.com and my app is at https://s01.demo.deploybot.dev"`+extra+`}`, nil), 200, "")
		}
		return me
	}
	end := func(me *visitor) { want(t, me.do("POST", "/demo/end", `{}`, nil), 200, "") }
	keep := func(me *visitor) any { return me.do("GET", "/demo/chat/conversation", "", nil).body["keep"] }

	yes := visit("198.51.100.1", `,"keep":true,"language":"zh-TW"`)
	if keep(yes) != "on" {
		t.Errorf("the page is told %v", keep(yes))
	}
	want(t, yes.do("POST", "/demo/chat/forget", "", func(r *http.Request) { r.Header.Set("Origin", "https://s02.demo.example.com") }), 403, "forbidden")
	end(yes)
	no := visit("198.51.100.2", `,"keep":true`)
	want(t, no.do("POST", "/demo/chat/forget", "", nil), 200, "")
	if keep(no) != "no" {
		t.Errorf("after a no the page is told %v", keep(no))
	}
	end(no)
	end(visit("198.51.100.3", `,"keep":true`, ``)) // one message of a page that showed no notice

	me := &visitor{a: a, address: "198.51.100.4"}
	want(t, me.do("POST", "/demo/ask/start", `{"turnstile":"pass","keep":true,"language":"en"}`, nil), 200, "")
	want(t, me.do("POST", "/demo/ask", `{"turn_id":"`+nextTurn()+`","text":"What does it cost?","keep":true,"language":"en"}`, nil), 200, "")
	want(t, me.do("POST", "/demo/ask/start", `{"turnstile":"pass","keep":true,"language":"en"}`, nil), 200, "") // a new one in its place

	h.close()
	k.mu.Lock()
	defer k.mu.Unlock()
	slices.SortFunc(k.kept, func(a, b visitorchat.Kept) int { return strings.Compare(a.Chat, b.Chat) })
	if len(k.kept) != 2 || k.kept[0].Chat != "ask" || k.kept[0].Language != "en" || k.kept[1].Chat != "demo" || k.kept[1].Language != "zh-TW" {
		t.Fatalf("handed over: %+v", k.kept)
	}
	turn := k.kept[1].Turns[0]
	if strings.Contains(turn.Question, "ada@") || strings.Contains(turn.Question, "s01.") || turn.Answer != "Done." || turn.End != visitorchat.KeptAnswered {
		t.Errorf("kept as %+v", turn)
	}
}
