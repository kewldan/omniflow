package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
)

// logRequestError records a handler failure in the process error log unless
// the client has already cancelled its request. A browser that closes a tab or
// navigates away cancels its in-flight requests; the resulting context.Canceled
// is the client going away, not a service fault, and must not reopen the
// operator error journal or page someone about it.
func logRequestError(logger *slog.Logger, request *http.Request, msg string, args ...any) {
	if errors.Is(request.Context().Err(), context.Canceled) {
		return
	}
	logger.ErrorContext(request.Context(), msg, args...)
}
