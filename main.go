package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"

	"fyne.io/fyne/v2"
	"github.com/webview/webview"
)

// showError prints msg to stderr and, on Windows or when guiMode is true,
// shows a blocking Fyne dialog before exiting with code 1. Never returns.
func showError(msg string, guiMode bool) {
	fmt.Fprintln(os.Stderr, msg)
	if guiMode || runtime.GOOS == "windows" {
		ShowFatalErrorDialog(msg) // internally calls os.Exit(1)
	}
	os.Exit(1)
}

func main() {
	attachParentConsole()

	opts, err := parseCommandLine(os.Args[1:], os.LookupEnv, os.Stdin, os.Stderr)
	// The browser inherits the environment, so do not pass the secrets on.
	for _, variable := range secretVariables {
		os.Unsetenv(variable.name)
	}
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil && opts.checkConfig {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err != nil {
		// Always show a dialog (interactive invocation), except in headless mode.
		showError(err.Error(), !opts.cfg.Headless)
	}

	switch {
	case opts.version:
		fmt.Println("webator " + appVersion())
		return
	case opts.editConfig:
		if err := runConfigEditor(opts.editConfigPath); err != nil {
			showError(fmt.Sprintf("error opening config editor: %v", err), true)
		}
		return
	case opts.checkConfig:
		summary, err := checkConfig(opts)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(summary)
		return
	}

	cfg := opts.cfg
	debug := &opts.debug

	// ── Validate required fields ───────────────────────────────────────────
	if cfg.AuthStartURL == "" && len(cfg.Destinations) == 0 {
		message := "error: --auth-start-url is required, or define destinations in the config file"
		if opts.configMissing {
			message += fmt.Sprintf(" (config file not found: %s)", opts.configPath)
		}
		showError(message, !cfg.Headless)
	}

	if cfg.Webview {
		if len(cfg.AuthStages) > 0 {
			showError("error: auth_stages is not supported in webview mode", true)
		}
		if cfg.AuthStartURL == "" {
			showError("error: destinations are not supported in webview mode, set auth_start_url", true)
		}
		if cfg.Headless {
			cfg.Headless = false
		}
		runWebview(&cfg, *debug)
		return
	}

	// ── Find browser ───────────────────────────────────────────────────────
	browserExec, err := findBrowser(&cfg, slog.Default())
	if err != nil {
		showError(fmt.Sprintf("error: %v", err), !cfg.Headless)
	}

	if cfg.Headless {
		runHeadless(&cfg, *debug, browserExec)
	} else {
		runGUI(&cfg, *debug, browserExec)
	}
}

func runHeadless(cfg *Config, debug bool, browserExec string) {
	// Destination selection (headless: numbered stdout/stdin menu).
	if len(cfg.Destinations) > 0 {
		entries := buildPickerEntries(cfg.Destinations)
		var chosen DestinationURL
		var parent *Destination
		if e, ok := singleSelectableEntry(entries); ok {
			// Only one selectable entry — skip the interactive prompt.
			chosen, parent = e.url, e.parent
		} else {
			var err error
			chosen, parent, err = selectDestinationHeadless(entries)
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: destination selection: %v\n", err)
				os.Exit(1)
			}
		}
		applyDestination(cfg, parent, chosen)
	}

	logger, logCleanup, err := setupLogger(cfg, debug)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error setting up logger: %v\n", err)
		os.Exit(1)
	}
	defer logCleanup()
	slog.SetDefault(logger)

	logger.Info("webator starting",
		slog.String("authStartUrl", cfg.AuthStartURL),
		slog.String("mode", determineMode(cfg).String()),
		slog.Bool("headless", true),
	)
	logEffectiveConfig(logger, cfg)

	baseCtx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()

	browserCtx, cancelBrowser, err := launchBrowser(baseCtx, cfg, browserExec, logger)
	if err != nil {
		logger.Error("failed to launch browser", slog.Any("error", err))
		os.Exit(1)
	}
	defer cancelBrowser()

	closeRequested := make(chan struct{})
	var closeOnce sync.Once
	if err := installKioskCloseButton(browserCtx, cfg, logger, func() {
		closeOnce.Do(func() {
			close(closeRequested)
			cancelBrowser()
			stopSignal()
		})
	}); err != nil {
		logger.Error("failed to install kiosk close button", slog.Any("error", err))
		os.Exit(1)
	}

	if err := runAuth(browserCtx, cfg, logger, func(string) {}); err != nil {
		select {
		case <-closeRequested:
			logger.Info("webator closed by kiosk close button")
			return
		default:
		}
		logger.Error("authentication failed", slog.Any("error", err))
		os.Exit(1)
	}

	if determineMode(cfg) == modeFullAuto {
		logger.Info("browser ready — press Ctrl+C to exit")
		<-baseCtx.Done()
	}

	logger.Info("webator exiting")
}

func runGUI(cfg *Config, debug bool, browserExec string) {
	gui := NewWebatorGUI(cfg, debug)

	var logger *slog.Logger
	var logCleanup func()
	if debug {
		logger = gui.Logger()
		logCleanup = func() {}
	} else {
		var err error
		logger, logCleanup, err = setupLogger(cfg, false)
		if err != nil {
			gui.ShowStartupError(fmt.Sprintf("failed to set up logger: %v", err))
		}
	}
	defer logCleanup()
	slog.SetDefault(logger)

	logger.Info("webator starting",
		slog.String("authStartUrl", cfg.AuthStartURL),
		slog.String("mode", determineMode(cfg).String()),
		slog.Bool("debug", debug),
	)

	baseCtx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()

	gui.Run(stopSignal, func() error {
		// Destination selection (GUI: Fyne picker or auto-select).
		if len(cfg.Destinations) > 0 {
			entries := buildPickerEntries(cfg.Destinations)
			var chosen DestinationURL
			var parent *Destination
			if e, ok := singleSelectableEntry(entries); ok {
				// Only one selectable entry — skip the picker.
				chosen, parent = e.url, e.parent
			} else {
				chosen, parent = gui.ShowDestinationPicker(entries)
			}
			applyDestination(cfg, parent, chosen)
			gui.UpdateInfoLabels(cfg.AuthStartURL, cfg.UsernameValue)
		}

		logEffectiveConfig(logger, cfg)
		gui.SetStatus("Starting browser...")

		browserCtx, cancelBrowser, err := launchBrowser(baseCtx, cfg, browserExec, logger)
		if err != nil {
			return err
		}
		gui.AddCleanup(cancelBrowser)

		closeRequested := make(chan struct{})
		var closeOnce sync.Once
		if err := installKioskCloseButton(browserCtx, cfg, logger, func() {
			closeOnce.Do(func() {
				close(closeRequested)
				cancelBrowser()
				stopSignal()
				gui.fyneApp.Quit()
			})
		}); err != nil {
			return err
		}

		if err := runAuth(browserCtx, cfg, logger, gui.SetStatus); err != nil {
			select {
			case <-closeRequested:
				logger.Info("webator closed by kiosk close button")
				return nil
			default:
			}
			return err
		}
		gui.WatchBrowser(browserCtx, baseCtx)
		return nil
	})
}

func runWebview(cfg *Config, debug bool) {
	controller := newWebviewController()

	if debug {
		gui := NewWebatorGUI(cfg, true)
		logger := gui.Logger()
		logCleanup := func() {}
		defer logCleanup()
		slog.SetDefault(logger)

		baseCtx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stopSignal()

		logger.Info("webator starting",
			slog.String("authStartUrl", cfg.AuthStartURL),
			slog.Bool("debug", debug),
			slog.Bool("webview", true),
		)
		logEffectiveConfig(logger, cfg)

		logger.Info("opening embedded webview", slog.String("url", cfg.AuthStartURL))
		w, err := newWebviewWindow(cfg, controller)
		if err != nil {
			logger.Error("failed to create embedded webview", slog.Any("error", err))
			os.Exit(1)
		}
		gui.AddCleanup(func() {
			w.Dispatch(func() {
				w.Exit()
			})
		})

		loopDone := make(chan struct{})
		go func() {
			ticker := time.NewTicker(16 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					fyne.Do(func() {
						if !w.Loop(false) {
							select {
							case <-loopDone:
							default:
								close(loopDone)
								gui.SetStatus("Embedded webview closed")
								gui.window.Close()
							}
						}
					})
				case <-baseCtx.Done():
					w.Dispatch(func() {
						w.Exit()
					})
					return
				}
			}
		}()

		gui.Run(stopSignal, func() error {
			gui.SetStatus("Starting embedded webview...")
			logger.Info("embedded webview running")

			authCtx := baseCtx
			if cfg.Timeout > 0 {
				var cancelAuth context.CancelFunc
				authCtx, cancelAuth = context.WithTimeout(baseCtx, time.Duration(cfg.Timeout)*time.Second)
				gui.AddCleanup(cancelAuth)
			}

			if err := runWebviewAuth(authCtx, cfg, logger, gui.SetStatus, w, controller); err != nil {
				return err
			}

			return nil
		})
		return
	}

	logger, logCleanup, err := setupLogger(cfg, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error setting up logger: %v\n", err)
		os.Exit(1)
	}
	defer logCleanup()
	slog.SetDefault(logger)

	baseCtx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()

	logger.Info("webator starting",
		slog.String("authStartUrl", cfg.AuthStartURL),
		slog.Bool("debug", debug),
		slog.Bool("webview", true),
	)
	logEffectiveConfig(logger, cfg)

	logger.Info("opening embedded webview", slog.String("url", cfg.AuthStartURL))
	w, err := newWebviewWindow(cfg, controller)
	if err != nil {
		logger.Error("failed to create embedded webview", slog.Any("error", err))
		os.Exit(1)
	}

	go func() {
		authCtx := baseCtx
		if cfg.Timeout > 0 {
			var cancelAuth context.CancelFunc
			authCtx, cancelAuth = context.WithTimeout(baseCtx, time.Duration(cfg.Timeout)*time.Second)
			defer cancelAuth()
		}
		if err := runWebviewAuth(authCtx, cfg, logger, func(string) {}, w, controller); err != nil {
			logger.Error("embedded auth failed", slog.Any("error", err))
			w.Dispatch(func() {
				w.Exit()
			})
		}
	}()

	w.Run()

	logger.Info("embedded webview closed")
	logger.Info("webator exiting")
}

func deriveWebviewTitle(cfg *Config) string {
	if cfg.WebviewTitle != "" {
		return cfg.WebviewTitle
	}
	if cfg.NavigateURL != "" {
		return titleFromURL(cfg.NavigateURL)
	}
	return titleFromURL(cfg.AuthStartURL)
}

func titleFromURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return raw
	}
	return parsed.Host
}

func newWebviewWindow(cfg *Config, controller *webviewController) (webview.WebView, error) {
	title := deriveWebviewTitle(cfg)
	if title == "" {
		title = "webator"
	}
	w := webview.New(webview.Settings{
		Title:                  title,
		URL:                    cfg.AuthStartURL,
		Width:                  cfg.ViewportWidth,
		Height:                 cfg.ViewportHeight,
		Resizable:              true,
		Debug:                  false,
		ExternalInvokeCallback: controller.callback,
	})
	if w == nil {
		return nil, fmt.Errorf("failed to create embedded webview")
	}
	return w, nil
}
