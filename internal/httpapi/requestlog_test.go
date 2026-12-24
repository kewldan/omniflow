package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

type countingHandler struct {
	mutex sync.Mutex
	count int
}

func (handler *countingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (handler *countingHandler) Handle(context.Context, slog.Record) error {
	handler.mutex.Lock()
	handler.count++
	handler.mutex.Unlock()
	return nil
}
func (handler *countingHandler) WithAttrs([]slog.Attr) slog.Handler { return handler }
func (handler *countingHandler) WithGroup(string) slog.Handler      { return handler }

func TestRequestCancellationIsNotLoggedAsAnError(t *testing.T) {
	t.Parallel()
	counter := &countingHandler{}
	logger := slog.New(counter)
	request := httptest.NewRequest(http.MethodGet, "/v1/account/overview", nil)

	logRequestError(logger, request, "live request failed", "error", "boom")
	if counter.count != 1 {
		t.Fatalf("a live request logged %d errors, want 1", counter.count)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled := request.WithContext(ctx)
	logRequestError(logger, cancelled, "cancelled request failed", "error", context.Canceled)
	if counter.count != 1 {
		t.Fatalf("a client cancellation logged %d errors, want 1", counter.count)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	timedOut := request.WithContext(ctx)
	logRequestError(logger, timedOut, "timed-out request failed", "error", context.DeadlineExceeded)
	if counter.count != 2 {
		t.Fatalf("a deadline timeout logged %d errors, want 2", counter.count)
	}
}
