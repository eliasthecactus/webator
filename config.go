package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// WaitOverride allows per-step timeout configuration.
type WaitOverride struct {
	TimeoutMs int `json:"timeout_ms"`
}

// DestinationURL represents a single navigable URL inside a Destination category.
// Fields left empty fall back to the enclosing Destination, then to the root Config.
type DestinationURL struct {
	Label              string      `json:"label"`
	Tag                string      `json:"tag"`
	AuthStartURL       string      `json:"auth_start_url"`
	AuthDoneURL        string      `json:"auth_done_url"`
	NavigateURL        string      `json:"navigate_url"`
	UsernameSelector   string      `json:"username_selector"`
	UsernameValue      string      `json:"username_value"`
	PasswordSelector   string      `json:"password_selector"`
	PasswordValue      string      `json:"password_value"`
	TOTPSecret         string      `json:"totp_secret"`
	TOTPSelector       string      `json:"totp_selector"`
	TOTPStep           int         `json:"totp_step"`
	SubmitSelector     string      `json:"submit_selector"`
	TOTPSubmitSelector string      `json:"totp_submit_selector"`
	DoneSelector       string      `json:"done_selector"`
	WaitAfterSubmitMs  int         `json:"wait_after_submit_ms"`
	AuthStages         []AuthStage `json:"auth_stages"`
	IgnoreCertErrors   *bool       `json:"ignore_cert_errors"`

	Kiosk                        *bool  `json:"kiosk"`
	KioskCloseButton             *bool  `json:"kiosk_close_button"`
	KioskCloseButtonLabel        string `json:"kiosk_close_button_label"`
	KioskCloseButtonPosition     string `json:"kiosk_close_button_position"`
	KioskCloseButtonSwapPosition *bool  `json:"kiosk_close_button_swap_position"`
	BrowserControls              *bool  `json:"browser_controls"`
	BrowserControlsPosition      string `json:"browser_controls_position"`
	BrowserControlsSwapPosition  *bool  `json:"browser_controls_swap_position"`
	StartMaximized               *bool  `json:"start_maximized"`
	AppMode                      *bool  `json:"app_mode"`
	Incognito                    *bool  `json:"incognito"`
	DisableContextMenu           *bool  `json:"disable_context_menu"`
	DisableDevTools              *bool  `json:"disable_dev_tools"`
	DisableTranslate             *bool  `json:"disable_translate"`
	DisablePinch                 *bool  `json:"disable_pinch"`
	DisableTouchAdjustment       *bool  `json:"disable_touch_adjustment"`
	KioskPrinting                *bool  `json:"kiosk_printing"`
	NoFirstRun                   *bool  `json:"no_first_run"`
	NoDefaultBrowserCheck        *bool  `json:"no_default_browser_check"`
}

// Destination groups one or more URLs under a named category.
// Selector/credential fields here apply to every URL in the group unless
// overridden at the DestinationURL level.
type Destination struct {
	Name                         string           `json:"name"`
	Tag                          string           `json:"tag"`
	UsernameSelector             string           `json:"username_selector"`
	UsernameValue                string           `json:"username_value"`
	PasswordSelector             string           `json:"password_selector"`
	PasswordValue                string           `json:"password_value"`
	TOTPSecret                   string           `json:"totp_secret"`
	TOTPSelector                 string           `json:"totp_selector"`
	TOTPStep                     int              `json:"totp_step"`
	SubmitSelector               string           `json:"submit_selector"`
	TOTPSubmitSelector           string           `json:"totp_submit_selector"`
	DoneSelector                 string           `json:"done_selector"`
	WaitAfterSubmitMs            int              `json:"wait_after_submit_ms"`
	AuthStages                   []AuthStage      `json:"auth_stages"`
	IgnoreCertErrors             *bool            `json:"ignore_cert_errors"`
	Kiosk                        *bool            `json:"kiosk"`
	KioskCloseButton             *bool            `json:"kiosk_close_button"`
	KioskCloseButtonLabel        string           `json:"kiosk_close_button_label"`
	KioskCloseButtonPosition     string           `json:"kiosk_close_button_position"`
	KioskCloseButtonSwapPosition *bool            `json:"kiosk_close_button_swap_position"`
	BrowserControls              *bool            `json:"browser_controls"`
	BrowserControlsPosition      string           `json:"browser_controls_position"`
	BrowserControlsSwapPosition  *bool            `json:"browser_controls_swap_position"`
	StartMaximized               *bool            `json:"start_maximized"`
	AppMode                      *bool            `json:"app_mode"`
	Incognito                    *bool            `json:"incognito"`
	DisableContextMenu           *bool            `json:"disable_context_menu"`
	DisableDevTools              *bool            `json:"disable_dev_tools"`
	DisableTranslate             *bool            `json:"disable_translate"`
	DisablePinch                 *bool            `json:"disable_pinch"`
	DisableTouchAdjustment       *bool            `json:"disable_touch_adjustment"`
	KioskPrinting                *bool            `json:"kiosk_printing"`
	NoFirstRun                   *bool            `json:"no_first_run"`
	NoDefaultBrowserCheck        *bool            `json:"no_default_browser_check"`
	URLs                         []DestinationURL `json:"urls"`
}

// Config holds all configuration for the automation run.
type Config struct {
	// Authentication URLs
	AuthStartURL string `json:"auth_start_url"`
	AuthDoneURL  string `json:"auth_done_url"`
	NavigateURL  string `json:"navigate_url"`

	// Credential selectors and values
	UsernameSelector string `json:"username_selector"`
	UsernameValue    string `json:"username_value"`
	PasswordSelector string `json:"password_selector"`
	PasswordValue    string `json:"password_value"`

	// TOTP configuration
	TOTPSecret   string `json:"totp_secret"`
	TOTPSelector string `json:"totp_selector"`
	TOTPStep     int    `json:"totp_step"` // 1 = before first submit, 2 = after first submit (default)

	// Form submit selectors
	SubmitSelector     string `json:"submit_selector"`
	TOTPSubmitSelector string `json:"totp_submit_selector"`
	DoneSelector       string `json:"done_selector"`

	// Configurable login flow. When set, it replaces the fixed
	// username/password/TOTP sequence and its selectors.
	AuthStages []AuthStage `json:"auth_stages"`

	// Browser settings
	BrowserPath                  string `json:"browser_path"`
	Headless                     bool   `json:"headless"`
	ViewportWidth                int    `json:"viewport_width"`
	ViewportHeight               int    `json:"viewport_height"`
	UserAgent                    string `json:"user_agent"`
	Kiosk                        bool   `json:"kiosk"`
	KioskCloseButton             *bool  `json:"kiosk_close_button"`
	KioskCloseButtonLabel        string `json:"kiosk_close_button_label"`
	KioskCloseButtonPosition     string `json:"kiosk_close_button_position"`
	KioskCloseButtonSwapPosition bool   `json:"kiosk_close_button_swap_position"`
	BrowserControls              bool   `json:"browser_controls"`
	BrowserControlsPosition      string `json:"browser_controls_position"`
	BrowserControlsSwapPosition  bool   `json:"browser_controls_swap_position"`
	StartMaximized               bool   `json:"start_maximized"`
	AppMode                      bool   `json:"app_mode"`
	Webview                      bool   `json:"webview"`
	Incognito                    bool   `json:"incognito"`
	DisableContextMenu           bool   `json:"disable_context_menu"`
	DisableDevTools              bool   `json:"disable_dev_tools"`
	DisableTranslate             bool   `json:"disable_translate"`
	DisablePinch                 bool   `json:"disable_pinch"`
	DisableTouchAdjustment       bool   `json:"disable_touch_adjustment"`
	KioskPrinting                bool   `json:"kiosk_printing"`
	OverscrollHistoryNavigation  int    `json:"overscroll_history_navigation"`
	PullToRefresh                int    `json:"pull_to_refresh"`
	DisableFeatures              string `json:"disable_features"`
	EdgeKioskType                string `json:"edge_kiosk_type"`
	NoFirstRun                   bool   `json:"no_first_run"`
	NoDefaultBrowserCheck        bool   `json:"no_default_browser_check"`
	WebviewTitle                 string `json:"webview_title"`

	// Network settings
	Proxy            string `json:"proxy"`
	IgnoreCertErrors bool   `json:"ignore_cert_errors"`

	// Timing and retry settings
	Timeout      int `json:"timeout"` // seconds
	RetryCount   int `json:"retry_count"`
	RetryDelayMs int `json:"retry_delay_ms"`

	// Logging
	LogLevel string `json:"log_level"`
	LogFile  string `json:"log_file"`

	// Wait tuning
	WaitAfterSubmitMs int                     `json:"wait_after_submit_ms"`
	PollIntervalMs    int                     `json:"poll_interval_ms"`
	WaitOverrides     map[string]WaitOverride `json:"wait_overrides"`

	// Multi-destination mode — when set, the user picks a destination before
	// the auth flow starts. AuthStartURL (and the selector/credential fields)
	// are populated from the chosen destination, overriding root-level values.
	Destinations []Destination `json:"destinations"`

	// overrides holds the --set arguments. They are applied again after a
	// destination was chosen, so that they win over its settings.
	overrides []configOverride
}

// defaultPollIntervalMs is used when poll_interval_ms is missing or 0.
const defaultPollIntervalMs = 250

// defaultConfig returns a Config populated with safe, sensible defaults.
func defaultConfig() Config {
	return Config{
		TOTPStep:                     2,
		Headless:                     false,
		ViewportWidth:                1920,
		ViewportHeight:               1080,
		Kiosk:                        false,
		KioskCloseButtonLabel:        "Close",
		KioskCloseButtonPosition:     "top-right",
		KioskCloseButtonSwapPosition: false,
		BrowserControls:              false,
		BrowserControlsPosition:      "top-left",
		BrowserControlsSwapPosition:  false,
		StartMaximized:               false,
		AppMode:                      true,
		Webview:                      false,
		Incognito:                    false,
		DisableContextMenu:           true,
		DisableDevTools:              true,
		DisableTranslate:             true,
		DisablePinch:                 true,
		DisableTouchAdjustment:       true,
		KioskPrinting:                true,
		OverscrollHistoryNavigation:  0,
		PullToRefresh:                0,
		DisableFeatures:              "DevTools",
		EdgeKioskType:                "fullscreen",
		NoFirstRun:                   true,
		NoDefaultBrowserCheck:        true,
		Timeout:                      60,
		RetryCount:                   3,
		RetryDelayMs:                 1500,
		LogLevel:                     "info",
		LogFile:                      filepath.Join(os.TempDir(), "browser-automation.log"),
		PollIntervalMs:               defaultPollIntervalMs,
	}
}

// loadConfig reads the JSON config file at path into a Config.
// If the file does not exist, it returns the defaults without error.
func loadConfig(path string) (Config, error) {
	if path == "" {
		return defaultConfig(), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultConfig(), nil
		}
		return defaultConfig(), err
	}
	return parseConfig(data)
}

// parseConfig layers the settings present in data on top of the defaults.
func parseConfig(data []byte) (Config, error) {
	cfg := defaultConfig()
	data, err := stripConfigComments(data)
	if err != nil {
		return cfg, err
	}
	if err := validateConfigJSON(data); err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	normalizeConfig(&cfg)
	return cfg, validateConfig(cfg)
}

// stripConfigComments removes "comment" and "comment_..." keys at every level.
// JSON has no comments, so configs use such keys to carry notes.
func stripConfigComments(data []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("invalid config: multiple JSON values")
	}
	var strip func(any)
	strip = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				if key == "comment" || strings.HasPrefix(key, "comment_") {
					delete(value, key)
					continue
				}
				strip(child)
			}
		case []any:
			for _, child := range value {
				strip(child)
			}
		}
	}
	strip(value)
	return json.Marshal(value)
}

// validateConfigJSON rejects misspelled/unsupported settings rather than
// silently ignoring them.
func validateConfigJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	return nil
}

// normalizeConfig replaces empty values that mean "use the default".
func normalizeConfig(cfg *Config) {
	if cfg.TOTPStep == 0 {
		cfg.TOTPStep = 2
	}
	if cfg.PollIntervalMs == 0 {
		cfg.PollIntervalMs = defaultPollIntervalMs
	}
	switch cfg.LogLevel = strings.ToLower(strings.TrimSpace(cfg.LogLevel)); cfg.LogLevel {
	case "":
		cfg.LogLevel = "info"
	case "warning":
		cfg.LogLevel = "warn"
	}
}

func validateConfig(cfg Config) error {
	if err := validatePosition("kiosk_close_button_position", cfg.KioskCloseButtonPosition); err != nil {
		return err
	}
	if err := validatePosition("browser_controls_position", cfg.BrowserControlsPosition); err != nil {
		return err
	}
	if cfg.TOTPStep != 1 && cfg.TOTPStep != 2 {
		return fmt.Errorf("totp_step must be 1 or 2")
	}
	if cfg.LogLevel != "debug" && cfg.LogLevel != "info" && cfg.LogLevel != "warn" && cfg.LogLevel != "error" {
		return fmt.Errorf("log_level must be debug, info, warn, or error")
	}
	for _, setting := range []struct {
		name  string
		value int
	}{
		{"timeout", cfg.Timeout},
		{"retry_count", cfg.RetryCount},
		{"retry_delay_ms", cfg.RetryDelayMs},
		{"wait_after_submit_ms", cfg.WaitAfterSubmitMs},
		{"poll_interval_ms", cfg.PollIntervalMs},
		{"viewport_width", cfg.ViewportWidth},
		{"viewport_height", cfg.ViewportHeight},
	} {
		if setting.value < 0 {
			return fmt.Errorf("%s must not be negative", setting.name)
		}
	}
	for _, setting := range []struct {
		name  string
		value int
	}{
		{"overscroll_history_navigation", cfg.OverscrollHistoryNavigation},
		{"pull_to_refresh", cfg.PullToRefresh},
	} {
		if setting.value < 0 || setting.value > 2 {
			return fmt.Errorf("%s must be 0, 1, or 2", setting.name)
		}
	}
	if err := validateStages("auth_stages", cfg.AuthStages); err != nil {
		return err
	}
	return validateDestinationTags(cfg.Destinations)
}

func validateDestinationTags(destinations []Destination) error {
	seenTags := map[string]string{}
	for destinationIndex, destination := range destinations {
		if err := validateScopedConfig(fmt.Sprintf("destinations[%d]", destinationIndex), destination.TOTPStep, destination.KioskCloseButtonPosition, destination.BrowserControlsPosition); err != nil {
			return err
		}
		if err := validateStages(fmt.Sprintf("destinations[%d].auth_stages", destinationIndex), destination.AuthStages); err != nil {
			return err
		}
		if err := validateTag(seenTags, destination.Tag, fmt.Sprintf("destination %q", destination.Name)); err != nil {
			return err
		}
		for urlIndex, target := range destination.URLs {
			if err := validateScopedConfig(fmt.Sprintf("destinations[%d].urls[%d]", destinationIndex, urlIndex), target.TOTPStep, target.KioskCloseButtonPosition, target.BrowserControlsPosition); err != nil {
				return err
			}
			if err := validateStages(fmt.Sprintf("destinations[%d].urls[%d].auth_stages", destinationIndex, urlIndex), target.AuthStages); err != nil {
				return err
			}
			if err := validateTag(seenTags, target.Tag, fmt.Sprintf("URL %q", target.Label)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateScopedConfig(name string, totpStep int, closePosition, controlsPosition string) error {
	if totpStep != 0 && totpStep != 1 && totpStep != 2 {
		return fmt.Errorf("%s.totp_step must be 1 or 2", name)
	}
	if err := validatePosition(name+".kiosk_close_button_position", closePosition); err != nil {
		return err
	}
	return validatePosition(name+".browser_controls_position", controlsPosition)
}

func validatePosition(name, value string) error {
	if value == "" || value == "top-left" || value == "top-right" || value == "bottom-left" || value == "bottom-right" {
		return nil
	}
	return fmt.Errorf("%s must be top-left, top-right, bottom-left, or bottom-right", name)
}

func validateTag(seen map[string]string, tag, owner string) error {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if tag == "" {
		return nil
	}
	if previous, exists := seen[tag]; exists {
		return fmt.Errorf("duplicate tag %q used by %s and %s", tag, previous, owner)
	}
	seen[tag] = owner
	return nil
}
