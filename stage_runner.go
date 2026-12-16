package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/pquerna/otp/totp"
)

const (
	// optionalStageTimeout is how long webator looks for an optional stage that
	// has no timeout of its own.
	optionalStageTimeout = 10 * time.Second
	totpPeriod           = 30 * time.Second
)

// loginRun is the state of one login including its retries. Sharing it between
// attempts makes sure that a one-time code is never submitted twice.
type loginRun struct {
	cfg      *Config
	logger   *slog.Logger
	statusFn func(string)

	lastTOTP string
	// passwordSent is set once the current attempt has submitted a password.
	passwordSent bool
}

// runStages executes cfg.AuthStages in order.
func (r *loginRun) runStages(ctx context.Context) error {
	stages := r.cfg.AuthStages
	defer r.forgetForm(ctx)

	var userTime time.Duration // extra time while the user finishes a manual stage
	for i := 0; i < len(stages); {
		next, err := r.waitForStage(ctx, i, userTime)
		if err != nil {
			return err
		}
		for ; i < next; i++ {
			r.logger.Info("optional stage skipped", slog.String("stage", stageLabel(stages[i], i)))
		}
		if i == len(stages) {
			break
		}

		userTime = 0
		if err := r.runStage(ctx, i); err != nil {
			return fmt.Errorf("stage %q: %w", stageLabel(stages[i], i), err)
		}
		if stages[i].Manual {
			userTime = r.stageTimeout(stages[i])
		}
		i++
	}
	return nil
}

func (r *loginRun) stageTimeout(stage AuthStage) time.Duration {
	if stage.TimeoutMs > 0 {
		return time.Duration(stage.TimeoutMs) * time.Millisecond
	}
	global := timeoutDuration(r.cfg.Timeout)
	if stage.Optional && global > optionalStageTimeout {
		return optionalStageTimeout
	}
	return global
}

// waitForStage waits until stage i, or a later one reachable by skipping
// optional stages, is on screen and returns its index. It returns the number of
// stages when everything that is left was skipped.
func (r *loginRun) waitForStage(ctx context.Context, i int, extra time.Duration) (int, error) {
	stages := r.cfg.AuthStages
	label := stageLabel(stages[i], i)
	r.logger.Info("waiting for stage", slog.Int("number", i+1), slog.String("stage", label))
	if extra == 0 {
		r.statusFn(fmt.Sprintf("Waiting for %s (%d/%d)...", label, i+1, len(stages)))
	}

	start := time.Now()
	timeout := r.stageTimeout(stages[i]) + extra
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Duration(r.cfg.PollIntervalMs) * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return i, fmt.Errorf("stage %q did not appear: %w", label, ctx.Err())

		case <-deadline.C:
			if !stages[i].Optional {
				return i, fmt.Errorf("stage %q did not appear: %w after %s waiting for %s",
					label, errWaitTimeout, time.Since(start).Round(time.Millisecond), strings.Join(stageTargets(stages[i]), ", "))
			}
			if i+1 == len(stages) {
				return i + 1, nil
			}
			return r.waitForStage(ctx, i+1, 0)

		case <-ticker.C:
			candidate := i
			for ; candidate < len(stages); candidate++ {
				if r.stageReady(ctx, stages[candidate]) {
					return candidate, nil
				}
				if !stages[candidate].Optional {
					break
				}
			}
			if candidate == len(stages) && loginComplete(ctx, r.cfg, r.logger) {
				return candidate, nil
			}
		}
	}
}

// stageTargets lists the selectors that must be visible before a stage starts.
// The submit button only counts when there is nothing to fill in, because many
// pages keep it disabled until the form is complete.
func stageTargets(stage AuthStage) []string {
	var targets []string
	if stage.WaitFor != "" {
		targets = append(targets, stage.WaitFor)
	}
	for _, field := range stage.Fields {
		targets = append(targets, field.Selector)
	}
	if len(stage.Fields) == 0 && stage.SubmitSelector != "" {
		targets = append(targets, stage.SubmitSelector)
	}
	return targets
}

func (r *loginRun) stageReady(ctx context.Context, stage AuthStage) bool {
	// An explicit wait_for replaces the automatic check for the previous form.
	js := stageReadyJS(stageTargets(stage), stage.WaitFor == "", r.logger)
	ready, err := chromedp.Run(ctx, chromedp.Evaluate[bool](js))
	if err != nil {
		// Transient while a page is loading.
		r.logger.Debug("stage check failed", slog.Any("error", err))
		return false
	}
	return ready
}

// runStage fills and submits a stage that is already on screen.
func (r *loginRun) runStage(ctx context.Context, i int) error {
	stage := r.cfg.AuthStages[i]
	label := stageLabel(stage, i)
	r.logger.Info("running stage", slog.Int("number", i+1), slog.String("stage", label))
	r.statusFn(fmt.Sprintf("%s (%d/%d)...", label, i+1, len(r.cfg.AuthStages)))

	if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](rememberFormJS(stage, r.logger))); err != nil {
		return fmt.Errorf("remember form: %w", err)
	}

	userField := ""
	for _, field := range stage.Fields {
		if field.Value == "" {
			if userField == "" {
				userField = field.Selector
			}
			continue
		}
		value, err := expandStageValue(field.Value, r.cfg, func() (string, error) { return r.freshTOTP(ctx) })
		if err != nil {
			return fmt.Errorf("value for %q: %w", field.Selector, err)
		}
		r.logger.Debug("filling stage field", slog.String("stage", label), slog.String("selector", field.Selector))
		if stageValueIsSensitive(field.Value) {
			// Set before typing: some pages submit on the last character.
			r.passwordSent = true
		}
		if err := fillStageField(ctx, field.Selector, value, r.logger); err != nil {
			return fmt.Errorf("fill %q: %w", field.Selector, err)
		}
	}
	if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](recordFormValuesJS)); err != nil {
		// Some pages submit on the last character and are already navigating.
		r.logger.Debug("could not record form values", slog.Any("error", err))
	}

	if stage.Manual {
		if userField != "" {
			if err := chromedp.Do(ctx, resolveSelector(userField, r.logger).focus()); err != nil {
				return fmt.Errorf("focus %q: %w", userField, err)
			}
		}
		r.logger.Info("waiting for the user to finish the stage", slog.String("stage", label))
		r.statusFn(fmt.Sprintf("Please complete %s in the browser", label))
		return nil
	}

	if stage.SubmitSelector == "" {
		return nil
	}
	if err := smartWait(ctx, stage.SubmitSelector, WaitOptions{
		Timeout:      r.stageTimeout(stage),
		PollInterval: time.Duration(r.cfg.PollIntervalMs) * time.Millisecond,
		Label:        label + " submit",
	}, r.logger); err != nil {
		return fmt.Errorf("waiting for submit button: %w", err)
	}
	if err := chromedp.Do(ctx, resolveSelector(stage.SubmitSelector, r.logger).click()); err != nil {
		return fmt.Errorf("click submit: %w", err)
	}

	pause := stage.WaitAfterSubmitMs
	if pause == 0 {
		pause = r.cfg.WaitAfterSubmitMs
	}
	return sleepContext(ctx, time.Duration(pause)*time.Millisecond)
}

// freshTOTP returns a one-time code this run has not used yet. Servers reject a
// code that is submitted twice, so it waits for the next one when necessary.
func (r *loginRun) freshTOTP(ctx context.Context) (string, error) {
	if err := r.waitForUnusedTOTP(ctx); err != nil {
		return "", err
	}
	code, err := totp.GenerateCode(r.cfg.TOTPSecret, time.Now())
	if err != nil {
		return "", fmt.Errorf("generate TOTP code: %w", err)
	}
	r.lastTOTP = code
	return code, nil
}

// waitForUnusedTOTP returns once the current code differs from the last one
// that was submitted.
func (r *loginRun) waitForUnusedTOTP(ctx context.Context) error {
	for r.lastTOTP != "" {
		now := time.Now()
		code, err := totp.GenerateCode(r.cfg.TOTPSecret, now)
		if err != nil {
			return fmt.Errorf("generate TOTP code: %w", err)
		}
		if code != r.lastTOTP {
			return nil
		}
		r.logger.Info("one-time code already used, waiting for the next one")
		r.statusFn("Waiting for the next one-time code...")
		if err := sleepContext(ctx, now.Truncate(totpPeriod).Add(totpPeriod).Sub(now)); err != nil {
			return err
		}
	}
	return nil
}

// forgetForm drops the form bookkeeping, which holds typed values, from the page.
func (r *loginRun) forgetForm(ctx context.Context) {
	if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](`void (delete window.__webatorForm)`)); err != nil {
		r.logger.Debug("could not clear form bookkeeping", slog.Any("error", err))
	}
}

// fillStageField types value into an input, or picks the matching entry when
// the element is a drop-down such as a domain list.
func fillStageField(ctx context.Context, selector, value string, logger *slog.Logger) error {
	rs := resolveSelector(selector, logger)
	result, err := chromedp.Run(ctx, chromedp.Evaluate[string](rs.selectOptionJS(value)))
	if err != nil {
		return err
	}
	switch result {
	case "selected":
		return nil
	case "missing":
		return fmt.Errorf("the drop-down has no such entry")
	}
	return chromedp.Do(ctx, rs.fill(value))
}

// loginComplete reports whether one of the configured success signals is present.
func loginComplete(ctx context.Context, cfg *Config, logger *slog.Logger) bool {
	if cfg.AuthDoneURL != "" {
		if currentURL, err := chromedp.Run(ctx, chromedp.Location()); err == nil && strings.Contains(currentURL, cfg.AuthDoneURL) {
			return true
		}
	}
	return cfg.DoneSelector != "" && quickCheck(ctx, cfg.DoneSelector, logger)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Single-page logins often show the next form in the same document, sometimes
// in the very same inputs. Right after a submit the old form is still visible,
// so its inputs must not be mistaken for the next stage. Webator therefore
// remembers the elements of the last form in window.__webatorForm; a real page
// load discards that by itself.

// rememberFormJS records the elements of a stage before they are filled.
func rememberFormJS(stage AuthStage, logger *slog.Logger) string {
	entries := make([]string, 0, len(stage.Fields)+1)
	for _, field := range stage.Fields {
		entries = append(entries, fmt.Sprintf(`{el: %s, field: true, user: %t}`,
			resolveSelector(field.Selector, logger).elementJS(), field.Value == ""))
	}
	if stage.SubmitSelector != "" {
		entries = append(entries, fmt.Sprintf(`{el: %s}`, resolveSelector(stage.SubmitSelector, logger).elementJS()))
	}
	return `void (window.__webatorForm = [` + strings.Join(entries, ", ") + `].filter(function(e){ return e.el; }))`
}

// recordFormValuesJS stores what the filled inputs hold before submitting.
const recordFormValuesJS = `(function(){
  (window.__webatorForm || []).forEach(function(e){ if (e.field) e.value = e.el.value; });
})()`

// stageReadyJS returns true when every target is visible and enabled and, with
// checkPrevious, the targets are not just the previous form still on screen.
func stageReadyJS(targets []string, checkPrevious bool, logger *slog.Logger) string {
	elements := make([]string, 0, len(targets))
	for _, target := range targets {
		elements = append(elements, resolveSelector(target, logger).elementJS())
	}
	check, _ := json.Marshal(checkPrevious)
	return `(function(){
  ` + elementStateJS + `
  var previous = window.__webatorForm || [];
  previous.forEach(function(e){ if (e.user && e.el.value) e.typed = true; });
  var targets = [` + strings.Join(elements, ", ") + `];
  if (!targets.every(usable)) return false;
  if (!` + string(check) + ` || !previous.length) return true;
  var samePlace = targets.every(function(t){ return previous.some(function(e){ return e.el === t; }); });
  if (!samePlace) return true;
  return previous.some(function(e){
    if (!e.el.isConnected || !rendered(e.el)) return true;
    if (e.user) return !!e.typed && e.el.value === '';
    return !!e.field && e.el.value !== e.value;
  });
})()`
}
