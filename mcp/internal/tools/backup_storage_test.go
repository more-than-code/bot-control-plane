package tools

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const (
	bsPath   = "GET /v1/orgs/" + lnOrg + "/backup-storage"
	bsStored = `{"storage":{"endpoint":"https://s3.eu-west-1.amazonaws.com","region":"eu-west-1","bucket":"old-backups","key_id":"AKIAPLANTED","recovery_key":"age1planted","created_at":"2026-12-29T10:00:00Z"}}`
)

func bsArgs(over map[string]any) map[string]any {
	args := map[string]any{"org_id": lnOrg, "endpoint": "https://s3.ap-southeast-2.amazonaws.com", "region": "ap-southeast-2", "bucket": "acme-backups"}
	for k, v := range over {
		args[k] = v
	}
	return args
}

func TestBackupStorageURL(t *testing.T) {
	api := linkClient(t, "https://console.example")
	place := storagePlace{"https://s3.ap-southeast-2.amazonaws.com", "ap-southeast-2", "acme-backups"}
	want := "https://console.example/backup-storage/" + lnOrg + "?bucket=acme-backups&endpoint=" + url.QueryEscape(place.Endpoint) + "&region=ap-southeast-2"
	if got := backupStorageURL(api, lnOrg, place); got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	if got := backupStorageURL(api, "x", place) + backupStorageURL(api, lnOrg, storagePlace{place.Endpoint + "/other", place.Region, place.Bucket}); got != "" {
		t.Fatalf("a link for a bad value: %q", got)
	}
}

func TestRequestBackupStorage(t *testing.T) {
	ask := func(status int, body string, args map[string]any) (bool, string, map[string]any, []string) {
		var calls []string
		cs := domainSession(t, map[string]domainReply{bsPath: {status, body}}, &calls)
		res, text, got := callVR(t, cs, "request_backup_storage", args)
		return res.IsError, text, got, calls
	}

	failed, text, got, calls := ask(http.StatusOK, okBody(`{"storage":null}`), bsArgs(nil))
	if failed || got["saved"] != false || got["current"] != nil || !strings.Contains(text, "acme-backups") || strings.Contains(text, "replaces") {
		t.Fatalf("none set: %q %v", text, got)
	}
	if len(calls) != 1 || calls[0] != bsPath {
		t.Fatalf("only one read: %v", calls)
	}

	failed, text, got, _ = ask(http.StatusOK, okBody(bsStored), bsArgs(nil))
	current, _ := got["current"].(map[string]any)
	if failed || got["saved"] != false || current["bucket"] != "old-backups" || len(current) != 3 || !strings.Contains(text, "replaces the storage set now, old-backups") {
		t.Fatalf("another set: %q %v", text, got)
	}

	same := strings.NewReplacer("https://s3.eu-west-1.amazonaws.com", "https://s3.ap-southeast-2.amazonaws.com", `"eu-west-1"`, `"ap-southeast-2"`, "old-backups", "acme-backups").Replace(bsStored)
	failed, text, got, _ = ask(http.StatusOK, okBody(same), bsArgs(nil))
	if failed || got["saved"] != true || got["console_url"] != nil || !strings.Contains(text, "request_database_setup") {
		t.Fatalf("saved: %q %v", text, got)
	}

	if failed, text, _, _ = ask(http.StatusForbidden, `{"code":"forbidden","msg":"not allowed"}`, bsArgs(nil)); !failed || !strings.HasPrefix(text, "forbidden") {
		t.Fatalf("no owner or admin: %q", text)
	}
	if failed, _, _, _ = ask(http.StatusOK, okBody(`{}`), bsArgs(nil)); !failed {
		t.Fatal("an answer without storage passed")
	}

	for name, bad := range map[string][]any{
		"org_id":   {"x", ""},
		"endpoint": {"http://s3.example.com", "https://s3.example.com/other-bucket", "https://s3.example.com/", "https://s3.example.com:8443", "https://localhost", "https://S3.example.com", "https://u@s3.example.com", "https://s3.example.com?x=1", ""},
		"region":   {"", "AP", "a b", strings.Repeat("a", 33)},
		"bucket":   {"", "ab", "a..b", "a/b", "Acme", strings.Repeat("a", 64)},
		"secret":   {"planted"},
		"key_id":   {"AKIAPLANTED"},
	} {
		for _, value := range bad {
			failed, text, _, calls := ask(http.StatusOK, okBody(`{"storage":null}`), bsArgs(map[string]any{name: value}))
			if !failed || len(calls) != 0 || strings.Contains(text, "planted") {
				t.Errorf("%s=%v: %q %v", name, value, text, calls)
			}
		}
	}
}

// At the large providers a host can name a bucket too, which would not be the
// one the page shows. console/tests/storage-link.test.ts has the same hosts.
func TestStorageHostWithBucket(t *testing.T) {
	for _, host := range []string{"acme.s3.amazonaws.com", "acme.s3.ap-southeast-2.amazonaws.com", "my.acme.s3.eu-west-1.amazonaws.com", "s3-acme.s3.eu-west-1.amazonaws.com", "s3.s3.eu-west-1.amazonaws.com", "acme.s3.cn-north-1.amazonaws.com.cn", "acme-1234.s3-accesspoint.eu-west-1.amazonaws.com", "acme.a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1.r2.cloudflarestorage.com", "acme.syd1.digitaloceanspaces.com", "acme.s3.us-west-004.backblazeb2.com", "acme.s3.ap-southeast-2.wasabisys.com", "acme.storage.googleapis.com"} {
		if (storagePlace{"https://" + host, "eu-west-1", "acme-backups"}).check() == nil {
			t.Errorf("%s passed", host)
		}
	}
	for _, host := range []string{"s3.amazonaws.com", "s3.ap-southeast-2.amazonaws.com", "s3.us-gov-west-1.amazonaws.com", "s3-us-west-2.amazonaws.com", "s3.dualstack.eu-west-1.amazonaws.com", "s3-fips.us-east-1.amazonaws.com", "s3.cn-north-1.amazonaws.com.cn", "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1.r2.cloudflarestorage.com", "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1.eu.r2.cloudflarestorage.com", "syd1.digitaloceanspaces.com", "s3.us-west-004.backblazeb2.com", "s3.wasabisys.com", "s3.ap-southeast-2.wasabisys.com", "storage.googleapis.com", "minio.example.com"} {
		if err := (storagePlace{"https://" + host, "eu-west-1", "acme-backups"}).check(); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
}
