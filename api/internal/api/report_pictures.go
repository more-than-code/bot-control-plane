package api

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/jsjson"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// Pictures of a report or an addition (api-v1 v1.119,
// docs/spec-report-pictures.md). They come in the request with the text, go on
// to Defect Drainer and are never stored, decoded or logged here. The kit
// checks their type and takes out their metadata.

const (
	maxReportPicture  = 5 << 20
	maxReportFormBody = feedback.MaxPictures*maxReportPicture + maxReportBody + 16<<10 // and the parts' headers
	// reportForms is how many requests with pictures are read or sent at once.
	// Each is in memory as a whole, several times, and the API's container has
	// 160 MB (docs/spec-report-pictures.md, "Load and abuse").
	reportForms = 1
	// reportFormRead is how long one may take to arrive: a phone can be slow.
	reportFormRead = 2 * time.Minute
	// reportFormPush is how long Defect Drainer may take to accept one.
	reportFormPush = 30 * time.Second

	msgReportFormsBusy = "other reports with pictures are being sent; try again in a moment"
)

// formRule limits a person's requests with pictures, refused ones too: the
// kit counts a report only after its body was read. The day's reports and
// additions fit in it, with half as many again for refused ones; at the default
// settings one slow sender holds the place an hour a day at most.
func (l ReportLimits) formRule() ratelimit.Rule {
	return ratelimit.Rule{Kind: "report-form", Window: 24 * time.Hour, Limit: (l.PersonReports + l.PersonAdditions) * 3 / 2}
}

// reportInput reads the body of a report or an addition, as JSON or as a form
// with pictures, and takes the caller's place among the reports on their way.
// name is the form's first part, which holds the JSON. done must be called when
// ok; reportInput writes the refusal itself.
func (s *Server) reportInput(w http.ResponseWriter, r *http.Request, p principal, name string) (body any, pictures [][]byte, done func(), ok bool) {
	kind, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "multipart/form-data" {
		// The body first: a slow one must not hold a place.
		if body, ok = reportBody(w, r); !ok {
			return nil, nil, nil, false
		}
		done, ok = s.startReport(w, r, p)
		return body, nil, done, ok
	}
	if p.agent() {
		s.failReport(w, &feedback.Invalid{Code: feedback.CodeInvalidBody})
		return nil, nil, nil, false
	}
	f := s.Feedback
	if f == nil {
		s.failReport(w, feedback.ErrUnavailable)
		return nil, nil, nil, false
	}
	// Its places first: a form is too large to read for someone who has to wait.
	leave, ok := s.enterReport(w, p.User.ID)
	if !ok {
		return nil, nil, nil, false
	}
	select {
	case f.forms <- struct{}{}:
	default:
		leave()
		writeCode(w, "conflict", msgReportFormsBusy)
		return nil, nil, nil, false
	}
	done = func() { <-f.forms; leave() }
	// Last before the read: a request that found no place costs nothing.
	if ok, wait := s.limitAllow(r.Context(), &s.reportFormLimits, f.limits.formRule(), p.User.ID.String()); !ok {
		done()
		writeRetryLimited(w, wait)
		return nil, nil, nil, false
	}
	// The last form's memory first: left as garbage it would add up with this one's.
	debug.FreeOSMemory()
	// Not every writer can move its deadline; the server's own then holds.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(reportFormRead))
	body, pictures, err := readReportForm(http.MaxBytesReader(w, r.Body, maxReportFormBody), params["boundary"], name)
	if err != nil {
		done()
		s.failReport(w, err)
		return nil, nil, nil, false
	}
	return body, pictures, done, true
}

// enterReport lets a person have one report on its way at a time.
func (s *Server) enterReport(w http.ResponseWriter, userID uuid.UUID) (leave func(), ok bool) {
	if _, busy := s.Feedback.sending.LoadOrStore(userID, true); busy {
		writeCode(w, "conflict", msgReportsBusy)
		return nil, false
	}
	return func() { s.Feedback.sending.Delete(userID) }, true
}

// readReportForm reads one part name with JSON, then up to feedback.MaxPictures
// parts "picture". Its error is an *feedback.Invalid.
func readReportForm(r io.Reader, boundary, name string) (body any, pictures [][]byte, err error) {
	bad := &feedback.Invalid{Code: feedback.CodeInvalidBody}
	if boundary == "" {
		return nil, nil, bad
	}
	form := multipart.NewReader(r, boundary)
	for first := true; ; first = false {
		part, err := form.NextRawPart()
		if errors.Is(err, io.EOF) && !first {
			return body, pictures, nil
		}
		switch {
		case err != nil:
			return nil, nil, bad
		case first:
			if part.FormName() != name {
				return nil, nil, bad
			}
			raw, err := readPart(part, maxReportBody)
			if err != nil || raw == nil {
				return nil, nil, bad
			}
			if body, err = jsjson.ParseBody(raw); err != nil {
				return nil, nil, bad
			}
		case part.FormName() != "picture":
			return nil, nil, bad
		case len(pictures) == feedback.MaxPictures:
			return nil, nil, &feedback.Invalid{Code: feedback.CodeInvalidPictures}
		default:
			raw, err := readPart(part, maxReportPicture)
			if err != nil {
				return nil, nil, bad
			}
			if raw == nil {
				return nil, nil, &feedback.Invalid{Code: feedback.CodeInvalidPictures}
			}
			pictures = append(pictures, raw)
		}
	}
}

// readPart returns nil for a part over the limit.
func readPart(part io.Reader, limit int64) ([]byte, error) {
	// Room for all of it at once: growing by copying costs a multiple of it.
	var buf bytes.Buffer
	buf.Grow(int(limit) + 1 + bytes.MinRead)
	n, err := buf.ReadFrom(io.LimitReader(part, limit+1))
	if err != nil || n > limit {
		return nil, err
	}
	return buf.Bytes(), nil
}
