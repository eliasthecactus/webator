package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
)

// selectorTester checks selectors in a browser window that stays open between
// tests, so the user can log in by hand and test the fields of later pages.
type selectorTester struct {
	launch func(cfg *Config) (context.Context, context.CancelFunc, error)

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	url    string
}

func newSelectorTester() *selectorTester {
	logger := slog.New(discardHandler{})
	return &selectorTester{launch: func(cfg *Config) (context.Context, context.CancelFunc, error) {
		path, err := findBrowser(cfg, logger)
		if err != nil {
			return nil, nil, err
		}
		return launchBrowser(context.Background(), cfg, path, logger)
	}}
}

// selectorTestWait is how long a test waits for an element to show up.
const selectorTestWait = 3 * time.Second

// test looks for selector on the page the test browser currently shows. The
// browser is started on cfg.AuthStartURL when it is not running yet.
func (s *selectorTester) test(cfg Config, selector string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if selector == "" {
		return "", fmt.Errorf("enter a selector first")
	}
	if err := s.open(cfg); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 2*selectorTestWait)
	defer cancel()

	rs := resolveSelector(selector, slog.New(discardHandler{}))
	var result selectorTestResult
	for start := time.Now(); ; {
		var err error
		result, err = chromedp.Run(ctx, chromedp.Evaluate[selectorTestResult](rs.testJS()))
		if err == nil && (result.Usable || result.Error != "") {
			break
		}
		if time.Since(start) > selectorTestWait {
			if err != nil {
				return "", fmt.Errorf("could not check the page: %w", err)
			}
			break
		}
		if err := sleepContext(ctx, 200*time.Millisecond); err != nil {
			return "", err
		}
	}

	switch {
	case result.Error != "":
		return "", fmt.Errorf("the selector is not valid: %s", result.Error)
	case result.Count == 0:
		return "", fmt.Errorf("not found on %s. If it is on a later page, go there in the test browser and test again", result.URL)
	case !result.Usable:
		return "", fmt.Errorf("found, but hidden or disabled on %s", result.URL)
	case result.Count > 1:
		return fmt.Sprintf("Found %d times, webator uses the first one (highlighted)", result.Count), nil
	default:
		return "Found (highlighted in the test browser)", nil
	}
}

func (s *selectorTester) open(cfg Config) error {
	if s.ctx != nil && s.ctx.Err() != nil {
		s.closeLocked() // the user closed the window
	}
	if cfg.AuthStartURL == "" {
		return fmt.Errorf("set the auth start URL first")
	}
	if s.ctx == nil {
		// A plain window, whatever the config says: no kiosk, and with an
		// address bar and developer tools to look up other selectors.
		cfg.Headless = false
		cfg.Kiosk, cfg.AppMode, cfg.DisableDevTools, cfg.DisableContextMenu = false, false, false, false
		cfg.DisableFeatures = ""
		ctx, cancel, err := s.launch(&cfg)
		if err != nil {
			return err
		}
		s.ctx, s.cancel, s.url = ctx, cancel, ""
	}
	if s.url != cfg.AuthStartURL {
		ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
		defer cancel()
		if err := chromedp.Do(ctx, chromedp.Navigate(cfg.AuthStartURL)); err != nil {
			return fmt.Errorf("open %s: %w", cfg.AuthStartURL, err)
		}
		s.url = cfg.AuthStartURL
	}
	return nil
}

// close shuts the test browser down.
func (s *selectorTester) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
}

func (s *selectorTester) closeLocked() {
	if s.cancel != nil {
		s.cancel()
	}
	s.ctx, s.cancel, s.url = nil, nil, ""
}

type selectorTestResult struct {
	URL    string `json:"url"`
	Count  int    `json:"count"`
	Usable bool   `json:"usable"`
	Error  string `json:"error"`
}

// testJS counts the matches and briefly outlines the first usable one.
func (rs resolvedSelector) testJS() string {
	count := `document.querySelectorAll(` + jsString(rs.raw) + `).length`
	if rs.stype == selectorXPath {
		count = `document.evaluate(` + jsString(rs.raw) + `, document, null, XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null).snapshotLength`
	}
	return `(function(){
  ` + elementStateJS + `
  var result = {url: location.href, count: 0, usable: false, error: ''};
  try { result.count = ` + count + `; } catch(e) { result.error = e.message; return result; }
  var el = ` + rs.elementJS() + `;
  result.usable = usable(el);
  if (result.usable) {
    el.scrollIntoView({block: 'center'});
    if (el.__webatorOutline === undefined) el.__webatorOutline = el.style.outline;
    el.style.outline = '3px solid #f59e0b';
    clearTimeout(el.__webatorTimer);
    el.__webatorTimer = setTimeout(function(){ el.style.outline = el.__webatorOutline; delete el.__webatorOutline; }, 4000);
  }
  return result;
})()`
}
