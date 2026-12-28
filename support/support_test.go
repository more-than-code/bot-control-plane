package support

import (
	"context"
	"errors"
	"net/http"
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
)

func TestErrorKindTellsNothingOfTheMessage(t *testing.T) {
	refused := &sdk.Error{StatusCode: http.StatusUnauthorized}
	for err, want := range map[error]any{refused: http.StatusUnauthorized, context.DeadlineExceeded: "deadline", errors.New("private"): "other"} {
		if got := ErrorKind(err); got != want {
			t.Errorf("%v, want %v", got, want)
		}
	}
}
