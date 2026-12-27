package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// A person's own profile (api-v1 v1.123, migration 0076, spec
// docs/spec-profile-page.md).

// Avatar is an uploaded picture. Data and ContentType are what the kit's
// profile.CheckPicture returned.
type Avatar struct {
	ContentType string
	Data        []byte
	// Version is 16 hex characters of the picture's SHA-256.
	Version string
}

// AvatarPath is the address of a person's uploaded picture on the API's own
// origin. It changes with the picture, so a browser can keep it for good.
func AvatarPath(userID uuid.UUID, version string) string {
	return "/v1/users/" + userID.String() + "/avatar?v=" + version
}

// OwnAction is how often a person did one allowed action on one day through
// one channel in one project, nil outside a project.
type OwnAction struct {
	Day       time.Time
	Action    string
	Via       string
	ProjectID *uuid.UUID
	Count     int
}

// ProfileStore is implemented by both stores.
type ProfileStore interface {
	// SetUserName saves the name the person chose. From then on a sign-in
	// with a provider leaves the name alone.
	SetUserName(ctx context.Context, userID uuid.UUID, name string, at time.Time) (User, error)
	// PutAvatar saves an uploaded picture in place of any other, and
	// DeleteAvatar leaves the person without one. From then on a sign-in with
	// a provider leaves the picture alone.
	PutAvatar(ctx context.Context, userID uuid.UUID, a Avatar, at time.Time) error
	DeleteAvatar(ctx context.Context, userID uuid.UUID, at time.Time) error
	// GetAvatar is the uploaded picture of an account that is not disabled,
	// else ErrNotFound.
	GetAvatar(ctx context.Context, userID uuid.UUID) (Avatar, error)
	// OwnActions are the person's allowed audit rows since a time by UTC day,
	// newest day first.
	OwnActions(ctx context.Context, userID uuid.UUID, since time.Time) ([]OwnAction, error)
}
