package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/webview/webview"
)

// browserWebview runs the webview login against a real browser page.
type browserWebview struct {
	webview.WebView
	ctx context.Context
}

func (b browserWebview) Dispatch(run func()) { go run() }
func (b browserWebview) Eval(js string) error {
	return chromedp.Do(b.ctx, chromedp.Evaluate[chromedp.Void](js))
}

func newBrowserWebview(t *testing.T, cfg *Config, controller *webviewController) (browserWebview, *slog.Logger) {
	t.Helper()
	ctx, logger := stageBrowser(t, cfg)
	if err := chromedp.Listen(ctx, func(event any) {
		if call, ok := event.(*runtime.EventBindingCalled); ok && call.Name == "webviewInvoke" {
			controller.callback(nil, call.Payload)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
		if _, err := cdp.Call(ctx, target, runtime.AddBinding, runtime.AddBindingParams{Name: "webviewInvoke"}); err != nil {
			return err
		}
		_, err := cdp.Call(ctx, target, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
			Source: `window.external = {invoke: function(text){ window.webviewInvoke(text); }};`,
		})
		return err
	}), chromedp.Navigate(cfg.AuthStartURL)); err != nil {
		t.Fatal(err)
	}
	return browserWebview{ctx: ctx}, logger
}

func TestWebviewLogin(t *testing.T) {
	site := newLoginSite(t)
	cfg := stageConfig(site.URL + "/ad-first")
	cfg.UsernameSelector = "(//input)[1]"
	cfg.PasswordSelector = "#password"
	cfg.SubmitSelector = "#go"
	cfg.TOTPSelector = "/html/body/form/input[@id='passcode']"
	cfg.TOTPSubmitSelector = "//button[.='Verify']"
	cfg.AuthDoneURL, cfg.NavigateURL = site.URL+"/desktops", site.URL+"/session"
	controller := newWebviewController()
	w, logger := newBrowserWebview(t, cfg, controller)

	if err := runWebviewAuth(w.ctx, cfg, logger, ignoreStatus, w, controller); err != nil {
		t.Fatal(err)
	}
	checkLog(t, site.log(), `ad:alice:p"a'ss\{{username}}`, "radius::CODE")
	eventually(t, "the navigation", func() bool {
		url, err := chromedp.Run(w.ctx, chromedp.Location())
		return err == nil && strings.HasSuffix(url, "/session")
	})
}

func TestWebviewLoginStopsWhenCancelled(t *testing.T) {
	site := newLoginSite(t)
	cfg := stageConfig(site.URL + "/ad")
	cfg.AuthDoneURL, cfg.NavigateURL = "/never", site.URL
	controller := newWebviewController()
	w, logger := newBrowserWebview(t, cfg, controller)
	ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
	defer cancel()
	if err := runWebviewAuth(ctx, cfg, logger, ignoreStatus, w, controller); err == nil {
		t.Fatal("expected an error")
	}
}

func TestWebviewTitle(t *testing.T) {
	for want, cfg := range map[string]Config{
		"Mine":      {WebviewTitle: "Mine", NavigateURL: "https://b/x"},
		"b.example": {AuthStartURL: "https://a.example/", NavigateURL: "https://b.example/x"},
		"a.example": {AuthStartURL: "https://a.example/"},
		"nonsense":  {AuthStartURL: "nonsense"},
	} {
		if got := deriveWebviewTitle(&cfg); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
