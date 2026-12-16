package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestBuildDisableFeatures(t *testing.T) {
	if got := buildDisableFeatures(" A,B ", true); got != "BlinkGenPropertyTrees,Translate,A,B" {
		t.Fatalf("got %q", got)
	}
	if got := buildDisableFeatures("", false); strings.Contains(got, "Translate") {
		t.Fatalf("translation is still disabled: %q", got)
	}
}

func TestFindBrowserUsesConfiguredPath(t *testing.T) {
	logger := slog.New(discardHandler{})
	path := filepath.Join(t.TempDir(), "browser")
	if _, err := findBrowser(&Config{BrowserPath: path}, logger); err == nil {
		t.Fatal("expected a missing browser to be rejected")
	}
	if err := os.WriteFile(path, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := findBrowser(&Config{BrowserPath: path}, logger); err != nil || got != path {
		t.Fatalf("got %q, %v", got, err)
	}
}

// Every browser setting has to reach the browser's command line.
func TestBrowserSettingsReachTheBrowser(t *testing.T) {
	commandLine := func(change func(*Config)) string {
		cfg := defaultConfig()
		change(&cfg)
		ctx, _ := stageBrowser(t, &cfg)
		if err := chromedp.Do(ctx, chromedp.Navigate("chrome://version")); err != nil {
			t.Fatal(err)
		}
		arguments, err := chromedp.Run(ctx, chromedp.Text(chromedp.CSS("#command_line")))
		if err != nil {
			t.Fatal(err)
		}
		return " " + arguments + " "
	}
	defaults := commandLine(func(*Config) {})
	for _, want := range []string{" --disable-pinch ", " --disable-touch-adjustment ", " --overscroll-history-navigation=0 ", " --pull-to-refresh=0 "} {
		if !strings.Contains(defaults, want) {
			t.Errorf("missing %q in %s", want, defaults)
		}
	}
	changed := commandLine(func(c *Config) {
		c.DisablePinch, c.DisableTouchAdjustment, c.OverscrollHistoryNavigation, c.PullToRefresh = false, false, 1, 2
	})
	for _, want := range []string{" --overscroll-history-navigation=1 ", " --pull-to-refresh=2 "} {
		if !strings.Contains(changed, want) {
			t.Errorf("missing %q in %s", want, changed)
		}
	}
	if strings.Contains(changed, "--disable-pinch") || strings.Contains(changed, "--disable-touch-adjustment") {
		t.Errorf("settings are still disabled: %s", changed)
	}
}

func TestUserAgent(t *testing.T) {
	for _, configured := range []string{"", "webator-test"} {
		cfg := defaultConfig()
		cfg.UserAgent = configured
		ctx, _ := stageBrowser(t, &cfg)
		if err := chromedp.Do(ctx, chromedp.Navigate("about:blank")); err != nil {
			t.Fatal(err)
		}
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](`navigator.userAgent`))
		if err != nil {
			t.Fatal(err)
		}
		if configured != "" && got != configured {
			t.Errorf("got %q, want %q", got, configured)
		}
		if configured == "" && (!strings.Contains(got, "Chrome/") || strings.Contains(got, "Headless")) {
			t.Errorf("unexpected default user agent %q", got)
		}
	}
}

func TestSelectorKinds(t *testing.T) {
	site := newLoginSite(t)
	cfg := stageConfig(site.URL + "/ad")
	ctx, logger := stageBrowser(t, cfg)
	if err := chromedp.Do(ctx, chromedp.Navigate(cfg.AuthStartURL)); err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{"#username", "input[name=u]", "//input", "(//input)[1]", "/html/body/form/input", ".//input[@id='username']"} {
		if !quickCheck(ctx, selector, logger) {
			t.Errorf("%s was not found", selector)
			continue
		}
		if err := chromedp.Do(ctx, resolveSelector(selector, logger).fill(selector)); err != nil {
			t.Errorf("%s: %v", selector, err)
			continue
		}
		if got, err := chromedp.Run(ctx, chromedp.Value(chromedp.CSS("#username"))); err != nil || got != selector {
			t.Errorf("%s: got %q, %v", selector, got, err)
		}
	}
	for _, selector := range []string{"#nope", "//nope", "][", "//["} {
		if quickCheck(ctx, selector, logger) {
			t.Errorf("%s should not be found", selector)
		}
	}
}

func TestCloseButtonClosesWebator(t *testing.T) {
	site := newLoginSite(t)
	cfg := stageConfig(site.URL + "/ad")
	cfg.Kiosk, cfg.KioskCloseButtonLabel, cfg.BrowserControls = true, "Ende", true
	ctx, logger := stageBrowser(t, cfg)
	closed := make(chan struct{})
	if err := installKioskCloseButton(ctx, cfg, logger, func() { close(closed) }); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(cfg.AuthStartURL), chromedp.Click("//button[.='Refresh']")); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Click("//button[.='Ende']")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the close button had no effect")
	}
}

func TestSelectorTester(t *testing.T) {
	site := newLoginSite(t)
	cfg := stageConfig(site.URL + "/ad")
	var launches int
	var browser context.Context
	tester := &selectorTester{launch: func(cfg *Config) (context.Context, context.CancelFunc, error) {
		launches++
		ctx, cancel := context.WithCancel(context.Background())
		_ = ctx
		browser, _ = stageBrowser(t, cfg)
		return browser, cancel, nil
	}}
	defer tester.close()

	tests := []struct{ selector, want, wantError string }{
		{"", "", "enter a selector"},
		{"#username", "Found (", ""},
		{"//input", "Found 2 times", ""},
		{"#missing", "", "not found on " + site.URL + "/ad"},
		{"//[", "", "not valid"},
	}
	for _, test := range tests {
		message, err := tester.test(*cfg, test.selector)
		if test.wantError != "" {
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Errorf("%q: got %q, %v", test.selector, message, err)
			}
		} else if err != nil || !strings.HasPrefix(message, test.want) {
			t.Errorf("%q: got %q, %v", test.selector, message, err)
		}
	}

	// The user moves on to a later page; the tester must stay there.
	if err := chromedp.Do(browser, chromedp.Navigate(site.URL+"/desktops")); err != nil {
		t.Fatal(err)
	}
	if message, err := tester.test(*cfg, "#desktop"); err != nil {
		t.Fatalf("got %q, %v", message, err)
	}
	if launches != 1 {
		t.Fatalf("the browser was started %d times", launches)
	}
	if _, err := tester.test(Config{}, "#desktop"); err == nil {
		t.Fatal("expected a missing start URL to be reported")
	}
}

func TestLogger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "webator.log")
	logger, cleanup, err := setupLogger(&Config{LogFile: path, LogLevel: "warn"}, false)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("hidden")
	logger.Warn("shown")
	cleanup()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, _ := io.ReadAll(file)
	if text := string(data); strings.Contains(text, "hidden") || !strings.Contains(text, `"msg":"shown"`) {
		t.Fatalf("unexpected log: %s", text)
	}
}
