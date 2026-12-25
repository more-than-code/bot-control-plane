package backup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

const storageTries = 3

// storageClient sends or fetches one file by one signed link.
type storageClient struct {
	client *http.Client
	pause  time.Duration
}

func newStorageClient() storageClient {
	return storageClient{pause: 2 * time.Second, client: &http.Client{
		// A signed link names one object. A redirect would send the file
		// somewhere, or take one from somewhere, that the API did not choose.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// put uploads size bytes of body.
func (c storageClient) put(ctx context.Context, link string, body io.ReaderAt, size int64) error {
	return c.retry(ctx, ReasonUpload, ReasonUploadRefused, func() (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, link, io.NopCloser(io.NewSectionReader(body, 0, size)))
		if err != nil {
			return 0, err
		}
		req.ContentLength = size
		res, err := c.client.Do(req)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return res.StatusCode, nil
	})
}

// get downloads a file to out and checks it against want.
func (c storageClient) get(ctx context.Context, link string, out *os.File, want File) error {
	got, err := c.fetch(ctx, link, want.Bytes, func() (io.Writer, error) {
		if err := out.Truncate(0); err != nil {
			return nil, err
		}
		_, err := out.Seek(0, io.SeekStart)
		return out, err
	})
	if err == nil && got != want {
		return failure{reason: ReasonChecksum}
	}
	return err
}

// getDoc downloads a small file.
func (c storageClient) getDoc(ctx context.Context, link string) (sealedDoc, error) {
	var buf bytes.Buffer
	f, err := c.fetch(ctx, link, maxDoc, func() (io.Writer, error) { buf.Reset(); return &buf, nil })
	return sealedDoc{File: f, body: buf.Bytes()}, err
}

// maxDoc is far more than a manifest of 16 schemas needs.
const maxDoc = 32 << 20

// fetch downloads at most limit bytes to what open returns, which each try
// calls again. A longer file is not the one that was uploaded.
func (c storageClient) fetch(ctx context.Context, link string, limit int64, open func() (io.Writer, error)) (File, error) {
	var got File
	err := c.retry(ctx, ReasonDownload, ReasonDownloadRefused, func() (int, error) {
		w, err := open()
		if err != nil {
			return 0, failure{reason: ReasonDisk}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			return 0, err
		}
		res, err := c.client.Do(req)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return max(res.StatusCode, http.StatusMultipleChoices), nil
		}
		out := newSealedFile(w, limit)
		if _, err := io.Copy(out, res.Body); err != nil {
			return 0, err
		}
		got = out.file()
		return res.StatusCode, nil
	})
	if f := (failure{}); errors.As(err, &f) && f.reason == ReasonTooBig {
		return File{}, failure{reason: ReasonChecksum}
	}
	return got, err
}

// retry runs once up to three times: again when the storage cannot be reached
// or answers 5xx or 429, never when it refuses the link or the disk failed.
func (c storageClient) retry(ctx context.Context, down, refused Reason, once func() (int, error)) error {
	var last error
	for try := range storageTries {
		if try > 0 {
			select {
			case <-ctx.Done():
				return last
			case <-time.After(c.pause << (try - 1)):
			}
		}
		status, err := once()
		var f failure
		switch {
		case errors.As(err, &f):
			return f
		case err != nil:
			last = failure{reason: down}
		case status >= 200 && status < 300:
			return nil
		case status >= 500 || status == http.StatusTooManyRequests:
			last = failure{reason: down, code: strconv.Itoa(status)}
		default:
			return failure{reason: refused, code: strconv.Itoa(status)}
		}
	}
	return last
}

// validLink accepts an https link with a signature in its query.
func validLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery != ""
}
