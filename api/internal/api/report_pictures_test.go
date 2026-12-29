package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Pictures of a report (api-v1 v1.119, docs/spec-report-pictures.md).

type formPart struct {
	name string
	data []byte
}

func reportForm(t *testing.T, parts ...formPart) (contentType string, body []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		part, err := w.CreateFormFile(p.name, "Mira at home.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(p.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), buf.Bytes()
}

// testPNG is a picture with a text chunk, as a camera or an app writes one.
func testPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	// After the signature and IHDR. The kit does not check the checksum.
	chunk := append([]byte{0, 0, 0, 12}, "tEXtPlace: Akl"...)
	chunk = append(chunk[:4+4+12], 0, 0, 0, 0)
	return append(append(bytes.Clone(raw[:33]), chunk...), raw[33:]...)
}

func (rw *reportWorld) form(t *testing.T, tok, path string, wantStatus int, wantCode string, parts ...formPart) {
	t.Helper()
	contentType, body := reportForm(t, parts...)
	rw.raw(t, tok, path, contentType, bytes.NewReader(body), wantStatus, wantCode)
}

func (rw *reportWorld) raw(t *testing.T, tok, path, contentType string, body io.Reader, wantStatus int, wantCode string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, rw.http.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", contentType)
	res, err := rw.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var env envelope
	if err := json.NewDecoder(res.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != wantStatus || env.Code != wantCode {
		t.Fatalf("%s: %d %s, want %d %s", path, res.StatusCode, env.Code, wantStatus, wantCode)
	}
}

func TestReportPictures(t *testing.T) {
	rw := newReportWorld(t)
	rw.connect(t)
	img := testPNG(t)
	if !bytes.Contains(img, []byte("Place")) {
		t.Fatal("the test picture has no metadata")
	}
	picture := formPart{"picture", img}
	id := uuid.NewString()
	text := formPart{"report", []byte(reportJSON(id, "Looks wrong API_KEY=abc123", "b"))}

	rw.form(t, rw.tok, "/v1/reports", 201, "ok", text, picture, picture, picture, picture)
	posts := rw.dd.Posts()
	post := posts[len(posts)-1]
	if len(post.Pictures) != 4 || !strings.Contains(fmt.Sprint(post.Fields), "API_KEY=[REDACTED]") {
		t.Fatalf("%d pictures, fields %v", len(post.Pictures), post.Fields)
	}
	for _, private := range []string{"Place", "Mira", "abc123"} {
		if bytes.Contains(post.Body, []byte(private)) {
			t.Fatalf("%q was sent", private)
		}
	}

	additions := "/v1/reports/" + id + "/additions"
	rw.form(t, rw.tok, additions, 201, "ok", formPart{"addition", []byte(`{"addition_id":"` + uuid.NewString() + `"}`)}, picture)
	posts = rw.dd.Posts()
	if got := posts[len(posts)-1]; len(got.Pictures) != 1 {
		t.Fatalf("%d pictures added", len(got.Pictures))
	}
	// A form without a picture is a report of text.
	rw.form(t, rw.tok, "/v1/reports", 201, "ok", formPart{"report", []byte(reportJSON(uuid.NewString(), "a", "b"))})

	sent := len(rw.dd.Posts())
	fresh := formPart{"report", []byte(reportJSON(uuid.NewString(), "a", "b"))}
	big := append(bytes.Clone(img), make([]byte, maxReportPicture)...)
	for name, c := range map[string]struct {
		code  string
		parts []formPart
	}{
		"five":             {"invalid_pictures", []formPart{fresh, picture, picture, picture, picture, picture}},
		"over 5 MB":        {"invalid_pictures", []formPart{fresh, {"picture", big}}},
		"a GIF":            {"invalid_pictures", []formPart{fresh, {"picture", []byte("GIF89a..........")}}},
		"text":             {"invalid_pictures", []formPart{fresh, {"picture", []byte("hello")}}},
		"picture first":    {"invalid_body", []formPart{picture, fresh}},
		"another part":     {"invalid_body", []formPart{fresh, {"file", img}}},
		"not JSON":         {"invalid_body", []formPart{{"report", []byte("[")}}},
		"too much text":    {"invalid_body", []formPart{{"report", bytes.Repeat([]byte(" "), maxReportBody+1)}}},
		"nothing":          {"invalid_body", nil},
		"an addition's":    {"invalid_body", []formPart{{"addition", fresh.data}}},
		"no title, one ok": {"invalid_title", []formPart{{"report", []byte(reportJSON(uuid.NewString(), "", "b"))}, picture}},
	} {
		t.Run(name, func(t *testing.T) { rw.form(t, rw.tok, "/v1/reports", 400, c.code, c.parts...) })
	}
	contentType, body := reportForm(t, fresh, picture)
	rw.raw(t, rw.tok, "/v1/reports", contentType, bytes.NewReader(body[:len(body)-40]), 400, "invalid_body")
	rw.raw(t, rw.tok, "/v1/reports", "multipart/form-data", bytes.NewReader(body), 400, "invalid_body")
	// An agent sends text only.
	agent := tokenKind(t, rw.world, rw.owner.ID, store.KindDelegated)
	rw.form(t, agent, "/v1/reports", 400, "invalid_body", fresh, picture)
	if got := len(rw.dd.Posts()); got != sent {
		t.Fatalf("%d refused requests were sent", got-sent)
	}
	// Every place is free again.
	if n := len(rw.srv.Feedback.forms) + len(rw.srv.Feedback.slots); n != 0 {
		t.Fatalf("%d places held", n)
	}
	rw.form(t, rw.tok, "/v1/reports", 201, "ok", fresh, picture)
}

// One form at a time on the server, and text is not held up.
func TestReportFormPlaces(t *testing.T) {
	rw := newReportWorld(t)
	rw.connect(t)
	picture := formPart{"picture", testPNG(t)}
	send := func(tok string, status int, code string) {
		t.Helper()
		rw.form(t, tok, "/v1/reports", status, code, formPart{"report", []byte(reportJSON(uuid.NewString(), "a", "b"))}, picture)
	}
	for range reportForms {
		rw.srv.Feedback.forms <- struct{}{}
	}
	send(rw.tok, 409, "conflict")
	rw.call(t, rw.tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "a", "b"), 201, "ok")
	for range reportForms {
		<-rw.srv.Feedback.forms
	}

	// A person holds one place from before their first byte is read.
	mira := rw.user("mira@ex.com", "Mira")
	tok := rw.token(mira.ID)
	contentType, body := reportForm(t, formPart{"report", []byte(reportJSON(uuid.NewString(), "slow", "b"))}, picture)
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		rw.raw(t, tok, "/v1/reports", contentType, pr, 201, "ok")
	}()
	if _, err := pw.Write(body[:100]); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); len(rw.srv.Feedback.forms) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the slow form took no place")
		}
	}
	send(tok, 409, "conflict")
	send(rw.tok, 409, "conflict")
	if _, err := pw.Write(body[100:]); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	<-done
	send(rw.tok, 201, "ok")
}

// Refused forms count too, and past the limit no body is read.
func TestReportFormLimit(t *testing.T) {
	rw := newReportWorld(t)
	rw.connect(t)
	tok := rw.token(rw.user("mira@ex.com", "Mira").ID)
	bad := formPart{"picture", []byte("GIF89a..........")}
	report := func() formPart { return formPart{"report", []byte(reportJSON(uuid.NewString(), "a", "b"))} }
	for range testReportLimits.formRule().Limit {
		rw.form(t, tok, "/v1/reports", 400, "invalid_pictures", report(), bad)
	}
	contentType, body := reportForm(t, report(), formPart{"picture", testPNG(t)})
	unread := bytes.NewReader(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/reports", unread)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	rw.srv.Handler().ServeHTTP(rec, req)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || unread.Len() != len(body) {
		t.Fatalf("%d, Retry-After %q, %d of %d bytes read", rec.Code, rec.Header().Get("Retry-After"), len(body)-unread.Len(), len(body))
	}
	rw.form(t, tok, "/v1/reports/"+uuid.NewString()+"/additions", 429, "rate_limited", formPart{"addition", []byte("{}")})
	if n := len(rw.srv.Feedback.forms); n != 0 {
		t.Fatalf("%d places held", n)
	}
	// Text, and another person's pictures, still go through; a day later so do Mira's.
	rw.call(t, tok, http.MethodPost, "/v1/reports", reportJSON(uuid.NewString(), "a", "b"), 201, "ok")
	rw.form(t, rw.tok, "/v1/reports", 201, "ok", report(), formPart{"picture", testPNG(t)})
	rw.at = rw.at.Add(24 * time.Hour)
	rw.form(t, tok, "/v1/reports", 201, "ok", report(), formPart{"picture", testPNG(t)})
}
