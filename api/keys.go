package api

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

// The names of our programs in AWS's log, so that a call from anything else that
// has the login stands out.
const kmsProgram = "deploybot-api"

// kmsWait is between two tries of the check at the start.
const kmsWait = 10 * time.Second

// secretsKeeper seals and opens the stored secrets: with BOT_SECRETS_KEY, with
// the KMS key, or with both while the values move from one to the other. It is
// nil on a server with neither.
func secretsKeeper(ctx context.Context, cfg config.Config, log *slog.Logger) (*seal.Keeper, error) {
	key, err := config.LoadSecretsKey(cfg.SecretsKey, cfg.SecretsKeyFile)
	if err != nil {
		return nil, err
	}
	var box *seal.Box
	if key != nil {
		if box, err = seal.New(key); err != nil {
			return nil, err
		}
	}
	if !cfg.KMSConfigured() {
		return seal.NewKeeper(box, nil, 0), nil
	}
	secret, err := config.LoadKMSSecret(cfg.KMSSecret, cfg.KMSSecretFile)
	if err != nil {
		return nil, err
	}
	client, err := kms.New(kms.Options{Key: cfg.KMSKey, AccessKeyID: cfg.KMSAccessKeyID, Secret: secret, Program: kmsProgram})
	if err != nil {
		return nil, err
	}
	keeper := seal.NewKeeper(box, client, time.Duration(cfg.KMSCacheMinutes)*time.Minute)
	if err := checkKeys(ctx, keeper.Check, kmsWait, log); err != nil {
		return nil, err
	}
	return keeper, nil
}

// checkKeys locks and opens a test value before the server starts. It waits for
// an AWS that does not answer; a refusal ends the start and names the setting.
func checkKeys(ctx context.Context, check func(context.Context) error, wait time.Duration, log *slog.Logger) error {
	for {
		err := check(ctx)
		if !errors.Is(err, kms.ErrUnreachable) {
			return err
		}
		log.Error("the start waits: AWS KMS does not answer")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}
