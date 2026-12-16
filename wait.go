package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/chromedp/chromedp"
)

// errWaitTimeout marks errors caused by something not appearing in time.
var errWaitTimeout = errors.New("timeout")

// noTimeout stands in for "wait as long as it takes" (timeout: 0).
const noTimeout = 100 * 365 * 24 * time.Hour

// timeoutDuration converts the configured number of seconds; 0 means no limit.
func timeoutDuration(seconds int) time.Duration {
	if seconds <= 0 {
		return noTimeout
	}
	return time.Duration(seconds) * time.Second
}

// isTimeout reports whether err means that something did not happen in time.
func isTimeout(err error) bool {
	return errors.Is(err, errWaitTimeout) || errors.Is(err, context.DeadlineExceeded)
}

// WaitOptions controls how smartWait polls for element visibility.
type WaitOptions struct {
	Timeout      time.Duration
	PollInterval time.Duration
	Label        string
}

// smartWait polls for element visibility until the element becomes visible,
// the timeout elapses, or the context is cancelled.
//
//   - Emits a debug log on every poll attempt.
//   - Emits a single warn log if the element has not appeared after 3 seconds.
//   - Returns a descriptive error that includes the selector and elapsed time
//     on timeout.
func smartWait(ctx context.Context, sel string, opts WaitOptions, logger *slog.Logger) error {
	rs := resolveSelector(sel, logger)

	start := time.Now()
	deadline := time.NewTimer(opts.Timeout)
	defer deadline.Stop()

	ticker := time.NewTicker(opts.PollInterval)
	defer ticker.Stop()

	warnThreshold := 3 * time.Second
	warnEmitted := false

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("context cancelled while waiting for %q (label: %s, elapsed: %s): %w",
				sel, opts.Label, time.Since(start).Round(time.Millisecond), ctx.Err())

		case <-deadline.C:
			elapsed := time.Since(start).Round(time.Millisecond)
			return fmt.Errorf("%w after %s waiting for element %q (label: %s)", errWaitTimeout, elapsed, sel, opts.Label)

		case <-ticker.C:
			elapsed := time.Since(start)

			if !warnEmitted && elapsed > warnThreshold {
				logger.Warn("element taking longer than expected",
					slog.String("selector", sel),
					slog.String("label", opts.Label),
					slog.String("elapsed", elapsed.Round(time.Millisecond).String()),
				)
				warnEmitted = true
			}

			visible, err := chromedp.Run(ctx, chromedp.Evaluate[bool](rs.visibilityJS()))

			logger.Debug("poll attempt",
				slog.String("selector", sel),
				slog.String("label", opts.Label),
				slog.String("elapsed", elapsed.Round(time.Millisecond).String()),
				slog.Bool("visible", visible),
				slog.Any("evalErr", err),
			)

			if err != nil {
				// Evaluation errors are transient (page still loading); keep polling.
				continue
			}
			if visible {
				logger.Debug("element became visible",
					slog.String("selector", sel),
					slog.String("label", opts.Label),
					slog.String("elapsed", elapsed.Round(time.Millisecond).String()),
				)
				return nil
			}
		}
	}
}

// quickCheck performs a single, immediate visibility check for the given
// selector.  It returns false on any error or if the element is not visible.
func quickCheck(ctx context.Context, sel string, logger *slog.Logger) bool {
	rs := resolveSelector(sel, logger)

	visible, err := chromedp.Run(ctx, chromedp.Evaluate[bool](rs.visibilityJS()))
	if err != nil {
		logger.Debug("quickCheck eval error", slog.String("selector", sel), slog.Any("err", err))
		return false
	}
	return visible
}
