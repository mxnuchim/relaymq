package httpapi

import (
	"io"
	"log/slog"
)

// slogLogger is an alias so the test helper reads clearly.
type slogLogger = slog.Logger

// newDiscardLogger keeps expected-error tests from spamming the test output.
// The API logs genuinely unexpected errors at Error level, and several tests
// deliberately provoke failures.
func newDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
