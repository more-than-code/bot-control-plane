package tools

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// The backup storage of an organization (api-v1 v1.91,
// docs/spec-backup-storage-link.md). The agent knows the bucket and never the
// key: the values travel in a link to a console page where the person adds
// the credentials and saves. Nothing is stored for it, and the API refuses
// both writes to a delegated session.

// The same rules as the API's objstore, which checks again at Save. An
// endpoint with a path is refused here: the path could name another bucket
// than the one the page shows. So could a host, at the providers in
// storageProviderHost: there only the forms without a bucket pass. No list of
// providers is complete, so the page also asks the person about the endpoint.
// console/src/lib/storage-link.ts has the same patterns.
var (
	storageEndpointPattern = regexp.MustCompile(`^https://[a-z0-9-]+(\.[a-z0-9-]+)+$`)
	storageProviderHost    = regexp.MustCompile(`(^|\.)(amazonaws\.com(\.cn)?|cloudflarestorage\.com|digitaloceanspaces\.com|backblazeb2\.com|wasabisys\.com|googleapis\.com)$`)
	storagePlainHost       = regexp.MustCompile(`^(s3([.-](fips|dualstack|[a-z]{2,4}(-[a-z]+)+-[0-9]+))*\.amazonaws\.com(\.cn)?|[0-9a-f]{32}(\.[a-z]{2,10})?\.r2\.cloudflarestorage\.com|[a-z]{3}[0-9]\.digitaloceanspaces\.com|s3\.[a-z]{2,4}(-[a-z]+)+-[0-9]+\.backblazeb2\.com|s3(\.[a-z]{2,4}(-[a-z]+)+-[0-9]+)?\.wasabisys\.com|storage\.googleapis\.com)$`)
	storageRegionPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	storageBucketPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
)

const maxStorageEndpoint = 200

const requestBackupStorageSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["org_id", "endpoint", "region", "bucket"],
  "properties": {
    "org_id": {"type": "string", "format": "uuid", "description": "The organization (list_orgs, or a project's org_id in list_projects)."},
    "endpoint": {"type": "string", "maxLength": 200, "description": "The storage's address in lowercase, https, without a path and without the bucket's name, such as https://s3.ap-southeast-2.amazonaws.com."},
    "region": {"type": "string", "maxLength": 32, "description": "The bucket's region, such as ap-southeast-2."},
    "bucket": {"type": "string", "minLength": 3, "maxLength": 63, "description": "The bucket's name. Use a bucket of its own for backups."}
  }
}`

type storagePlace struct {
	Endpoint string `json:"endpoint"`
	Region   string `json:"region"`
	Bucket   string `json:"bucket"`
}

func (p storagePlace) check() error {
	switch {
	case len(p.Endpoint) > maxStorageEndpoint || !storageEndpointPattern.MatchString(p.Endpoint):
		return errors.New("endpoint must be https://<host> in lowercase, with no path, port or query")
	case hostNamesBucket(p.Endpoint):
		return errors.New("endpoint must be the provider's address without a bucket name in it, such as https://s3.ap-southeast-2.amazonaws.com; give the name in bucket")
	case !storageRegionPattern.MatchString(p.Region):
		return errors.New("region must be 1 to 32 lowercase letters, digits and dashes")
	case !storageBucketPattern.MatchString(p.Bucket) || strings.Contains(p.Bucket, ".."):
		return errors.New("bucket must be a bucket name: 3 to 63 lowercase letters, digits, dots and dashes")
	}
	return nil
}

func hostNamesBucket(endpoint string) bool {
	host := strings.TrimPrefix(endpoint, "https://")
	return storageProviderHost.MatchString(host) && !storagePlainHost.MatchString(host)
}

func registerBackupStorage(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "request_backup_storage",
		Title: "Ask for the backup storage's key",
		Description: "Make the link where the person saves the storage for an organization's database backups: one S3 bucket. You give the endpoint, region and bucket; they add the access key and the recovery key there and save with their passkey. " +
			"This tool changes nothing. Never ask for the access key ID, the secret access key or the recovery key in the chat, and never pass one here. " +
			"The bucket and a key that opens only this bucket (read, write and delete objects, list the bucket) must exist first. " +
			"Returns current (the storage set now, without its key, or null), saved, which is true once exactly this place is set, and console_url while it is not: call again to see whether the person saved it. " +
			"When current names another place, tell the person that Save replaces it for every project of the organization. " +
			"Next, once saved: request_database_setup. " + linkRule +
			" Needs the owner or admin role in the organization. Does not contact any host or the storage.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(requestBackupStorageSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			OrgID string `json:"org_id"`
			storagePlace
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("org_id", in.OrgID); err != nil {
			return badRequest(err)
		}
		if err := in.check(); err != nil {
			return badRequest(err)
		}
		payload, fail := get(ctx, api, idPath("v1", "orgs", in.OrgID, "backup-storage"), nil)
		if fail != nil {
			return fail
		}
		return presentBackupStorage(api, in.OrgID, in.storagePlace, payload)
	})
}

func presentBackupStorage(api *apiclient.Client, orgID string, want storagePlace, payload json.RawMessage) *mcp.CallToolResult {
	var body struct {
		Storage json.RawMessage `json:"storage"`
	}
	var current *storagePlace
	if json.Unmarshal(payload, &body) != nil || len(body.Storage) == 0 || json.Unmarshal(body.Storage, &current) != nil {
		return toolError("error", "backup storage response was not usable")
	}
	out := struct {
		OrgID string `json:"org_id"`
		storagePlace
		Current    *storagePlace `json:"current"`
		Saved      bool          `json:"saved"`
		ConsoleURL string        `json:"console_url,omitempty"`
	}{OrgID: orgID, storagePlace: want, Current: current}
	var text string
	if current != nil && *current == want {
		out.Saved = true
		text = "The backup storage is saved: bucket " + want.Bucket + ". Next: request_database_setup for each database to back up."
	} else {
		out.ConsoleURL = backupStorageURL(api, orgID, want)
		text = "The person adds the access key and the recovery key for bucket " + want.Bucket + " and saves with their passkey."
		if current != nil {
			text += " This replaces the storage set now, " + publicString(current.Bucket) + " at " + publicString(current.Endpoint) + ", for every project of the organization."
		}
		if out.ConsoleURL == "" {
			text += " This server has no console address set, so there is no link: they do it in the organization's Settings, Backup storage."
		}
		text = withLink(text, out.ConsoleURL)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return toolError("error", "backup storage response was not usable")
	}
	return present(raw, text)
}
