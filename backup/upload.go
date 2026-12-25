package backup

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const uploadTries = 3

// uploader sends one file to one signed link.
type uploader struct {
	client *http.Client
	pause  time.Duration
}

func newUploader() uploader {
	return uploader{pause: 2 * time.Second, client: &http.Client{
		// A signed link names one object. A redirect would send the file
		// somewhere the API did not choose.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// put uploads size bytes of body. It tries again when the storage cannot be
// reached or answers 5xx or 429, never when it refuses the link.
func (u uploader) put(ctx context.Context, link string, body io.ReaderAt, size int64) error {
	var last error
	for try := range uploadTries {
		if try > 0 {
			select {
			case <-ctx.Done():
				return last
			case <-time.After(u.pause << (try - 1)):
			}
		}
		status, err := u.once(ctx, link, body, size)
		switch {
		case err != nil:
			last = failure{reason: ReasonUpload}
		case status >= 200 && status < 300:
			return nil
		case status >= 500 || status == http.StatusTooManyRequests:
			last = failure{reason: ReasonUpload, code: strconv.Itoa(status)}
		default:
			return failure{reason: ReasonUploadRefused, code: strconv.Itoa(status)}
		}
	}
	return last
}

func (u uploader) once(ctx context.Context, link string, body io.ReaderAt, size int64) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, link, io.NopCloser(io.NewSectionReader(body, 0, size)))
	if err != nil {
		return 0, err
	}
	req.ContentLength = size
	res, err := u.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	return res.StatusCode, nil
}

// validLink accepts an https link with a signature in its query.
func validLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery != ""
}
