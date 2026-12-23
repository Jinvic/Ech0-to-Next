package sync

import (
	"context"
	"errors"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
)

func withRetry(ctx context.Context, fn func() error) error {
	var last error
	for attempt := 0; attempt < 6; attempt++ {
		last = fn()
		if last == nil {
			return nil
		}
		var se *httputil.StatusError
		if !errors.As(last, &se) || !se.TooMany() {
			return last
		}
		wait := se.RetryAfter
		if wait <= 0 {
			wait = time.Duration(attempt+1) * time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return last
}
