package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"strings"
)

// commandLine is the result of parsing the arguments: the effective
// configuration plus everything that is not part of a config file.
type commandLine struct {
	cfg Config

	configPath     string
	configMissing  bool // --config names a file that does not exist
	editConfig     bool
	editConfigPath string
	debug          bool
	checkConfig    bool
	version        bool
}

// secretVariables are the environment variables that can replace the
// corresponding flags, which other users could read in the process list.
var secretVariables = []struct {
	name   string
	target func(*Config) *string
}{
	{"WEBATOR_USERNAME", func(c *Config) *string { return &c.UsernameValue }},
	{"WEBATOR_PASSWORD", func(c *Config) *string { return &c.PasswordValue }},
	{"WEBATOR_TOTP_SECRET", func(c *Config) *string { return &c.TOTPSecret }},
}

// flagBinder registers flags that overwrite a config setting, but only when
// they are given explicitly.
type flagBinder struct {
	set    *flag.FlagSet
	names  []string
	assign map[string]func(*Config)
}

func (b *flagBinder) bind(name string, assign func(*Config)) {
	b.names = append(b.names, name)
	b.assign[name] = assign
}

func (b *flagBinder) text(name, usage string, target func(*Config) *string) {
	value := b.set.String(name, "", usage)
	b.bind(name, func(c *Config) { *target(c) = *value })
}

func (b *flagBinder) number(name, usage string, target func(*Config) *int) {
	value := b.set.Int(name, 0, usage)
	b.bind(name, func(c *Config) { *target(c) = *value })
}

func (b *flagBinder) toggle(name string, fallback bool, usage string, target func(*Config) *bool) {
	value := b.set.Bool(name, fallback, usage)
	b.bind(name, func(c *Config) { *target(c) = *value })
}

// apply runs the assignments of all given flags in the order they were
// registered, so a newer alias wins over its legacy name.
func (b *flagBinder) apply(cfg *Config) {
	given := map[string]bool{}
	b.set.Visit(func(f *flag.Flag) { given[f.Name] = true })
	for _, name := range b.names {
		if given[name] {
			b.assign[name](cfg)
		}
	}
}

// parseCommandLine builds the effective configuration. Later sources win:
// config file, environment, flags, --password-stdin, --set.
func parseCommandLine(args []string, lookupEnv func(string) (string, bool), stdin io.Reader, output io.Writer) (commandLine, error) {
	var opts commandLine
	opts.cfg = defaultConfig()

	fs := flag.NewFlagSet("webator", flag.ContinueOnError)
	// Errors are reported by the caller. The flag package would print the whole
	// help text and the rejected value, which may be a secret.
	fs.SetOutput(io.Discard)
	b := &flagBinder{set: fs, assign: map[string]func(*Config){}}

	// ── General ────────────────────────────────────────────────────────────
	fs.StringVar(&opts.configPath, "config", "", "Path to JSON config file, or - to read it from standard input")
	fs.StringVar(&opts.editConfigPath, "edit-config", "", "Open a GUI editor for the JSON config file and exit")
	fs.BoolVar(&opts.checkConfig, "check-config", false, "Check the configuration without starting a browser and exit")
	fs.BoolVar(&opts.version, "version", false, "Print the version and exit")
	fs.BoolVar(&opts.debug, "debug", false, "Enable debug mode: verbose logging to stdout, browser visible")
	var assignments []string
	fs.Func("set", "Set any config setting as `key=value`, for example --set timeout=90. Can be repeated and wins over everything, including destinations", func(argument string) error {
		assignments = append(assignments, argument)
		return nil
	})
	tags := fs.String("destination-tags", "", "Comma-separated tags to restrict the destination picker (e.g. 'zabbix,ipam')")

	// ── URLs ───────────────────────────────────────────────────────────────
	b.text("auth-start-url", "URL to start authentication flow", func(c *Config) *string { return &c.AuthStartURL })
	b.text("auth-done-url", "URL fragment that indicates authentication success", func(c *Config) *string { return &c.AuthDoneURL })
	b.text("navigate-url", "URL to navigate to after successful authentication", func(c *Config) *string { return &c.NavigateURL })

	// ── Credentials ────────────────────────────────────────────────────────
	b.text("username-selector", "CSS/XPath selector for the username input", func(c *Config) *string { return &c.UsernameSelector })
	b.text("username-value", "Value to enter in the username field (or set WEBATOR_USERNAME)", func(c *Config) *string { return &c.UsernameValue })
	b.text("password-selector", "CSS/XPath selector for the password input", func(c *Config) *string { return &c.PasswordSelector })
	b.text("password-value", "Value to enter in the password field. Visible in the process list, prefer WEBATOR_PASSWORD or --password-stdin", func(c *Config) *string { return &c.PasswordValue })
	passwordStdin := fs.Bool("password-stdin", false, "Read the password from the first line of standard input")
	b.text("totp-secret", "Base32-encoded TOTP secret. Visible in the process list, prefer WEBATOR_TOTP_SECRET", func(c *Config) *string { return &c.TOTPSecret })
	b.text("totp-selector", "CSS/XPath selector for the TOTP input", func(c *Config) *string { return &c.TOTPSelector })
	b.text("totp-submit-selector", "CSS/XPath selector for the TOTP submit button", func(c *Config) *string { return &c.TOTPSubmitSelector })
	b.number("totp-step", "TOTP step: 1=before first submit, 2=after first submit (default 2)", func(c *Config) *int { return &c.TOTPStep })
	b.text("submit-selector", "CSS/XPath selector for the submit button", func(c *Config) *string { return &c.SubmitSelector })
	b.text("done-selector", "CSS/XPath selector that confirms login success", func(c *Config) *string { return &c.DoneSelector })

	// ── Browser ────────────────────────────────────────────────────────────
	b.text("browser-path", "Explicit path to Chrome/Edge binary", func(c *Config) *string { return &c.BrowserPath })
	b.toggle("headless", false, "Run the browser without a visible window", func(c *Config) *bool { return &c.Headless })
	b.number("viewport-width", "Browser viewport width in pixels (default 1920)", func(c *Config) *int { return &c.ViewportWidth })
	b.number("viewport-height", "Browser viewport height in pixels (default 1080)", func(c *Config) *int { return &c.ViewportHeight })
	b.text("user-agent", "Browser User-Agent string (default: the browser's own)", func(c *Config) *string { return &c.UserAgent })
	b.toggle("kiosk", false, "Run the browser in kiosk mode", func(c *Config) *bool { return &c.Kiosk })
	// The neutral close-button flags work in kiosk, app, and regular browser
	// modes. The kiosk-prefixed names remain supported for compatibility.
	for _, prefix := range []string{"kiosk-", ""} {
		legacy := ""
		if prefix != "" {
			legacy = " (legacy name of --close-button...)"
		}
		visible := fs.Bool(prefix+"close-button", false, "Show an injected close button in the browser window"+legacy)
		b.bind(prefix+"close-button", func(c *Config) { c.KioskCloseButton = visible })
		b.text(prefix+"close-button-label", "Text label for the injected close button"+legacy, func(c *Config) *string { return &c.KioskCloseButtonLabel })
		b.text(prefix+"close-button-position", "Position for the close button: top-left, top-right, bottom-left, or bottom-right"+legacy, func(c *Config) *string { return &c.KioskCloseButtonPosition })
		b.toggle(prefix+"close-button-swap-position", false, "Allow holding or right-clicking the close button to move it to the opposite side"+legacy, func(c *Config) *bool { return &c.KioskCloseButtonSwapPosition })
	}
	b.toggle("browser-controls", false, "Show injected back, forward, and refresh controls", func(c *Config) *bool { return &c.BrowserControls })
	b.text("browser-controls-position", "Position for browser controls: top-left, top-right, bottom-left, or bottom-right", func(c *Config) *string { return &c.BrowserControlsPosition })
	b.toggle("browser-controls-swap-position", false, "Allow holding or right-clicking browser controls to move them to the opposite side", func(c *Config) *bool { return &c.BrowserControlsSwapPosition })
	b.toggle("start-maximized", false, "Start the browser window maximized, including in app mode", func(c *Config) *bool { return &c.StartMaximized })
	b.toggle("app-mode", true, "Open the browser in app mode: no address bar, tabs, or toolbar (--app=URL)", func(c *Config) *bool { return &c.AppMode })
	b.toggle("webview", false, "Render the auth page in an embedded webview instead of launching an external browser", func(c *Config) *bool { return &c.Webview })
	b.text("webview-title", "Title for the embedded webview window", func(c *Config) *string { return &c.WebviewTitle })
	b.toggle("incognito", false, "Run the browser in an incognito/private session", func(c *Config) *bool { return &c.Incognito })
	b.toggle("disable-context-menu", true, "Disable the browser context menu", func(c *Config) *bool { return &c.DisableContextMenu })
	b.toggle("disable-dev-tools", true, "Prevent opening developer tools", func(c *Config) *bool { return &c.DisableDevTools })
	b.toggle("disable-translate", true, "Disable browser translation prompts", func(c *Config) *bool { return &c.DisableTranslate })
	b.toggle("disable-pinch", true, "Disable pinch/zoom gestures", func(c *Config) *bool { return &c.DisablePinch })
	b.number("overscroll-history-navigation", "Swipe to go back or forward: 0=off, 1=on, 2=touchscreen only", func(c *Config) *int { return &c.OverscrollHistoryNavigation })
	b.number("pull-to-refresh", "Pull to refresh: 0=off, 1=on, 2=touchscreen only", func(c *Config) *int { return &c.PullToRefresh })
	b.toggle("disable-touch-adjustment", true, "Disable touch adjustment UI", func(c *Config) *bool { return &c.DisableTouchAdjustment })
	b.toggle("kiosk-printing", true, "Enable kiosk-friendly printing behavior", func(c *Config) *bool { return &c.KioskPrinting })
	b.text("disable-features", "Additional browser features to disable", func(c *Config) *string { return &c.DisableFeatures })
	b.text("edge-kiosk-type", "Edge kiosk type to use when running in kiosk mode", func(c *Config) *string { return &c.EdgeKioskType })
	b.toggle("no-first-run", true, "Disable browser first-run checks", func(c *Config) *bool { return &c.NoFirstRun })
	b.toggle("no-default-browser-check", true, "Disable default browser check", func(c *Config) *bool { return &c.NoDefaultBrowserCheck })

	// ── Network ────────────────────────────────────────────────────────────
	b.text("proxy", "HTTP/HTTPS proxy URL (e.g. http://proxy:8080)", func(c *Config) *string { return &c.Proxy })
	b.toggle("ignore-cert-errors", false, "Ignore TLS certificate errors", func(c *Config) *bool { return &c.IgnoreCertErrors })

	// ── Timing and logging ─────────────────────────────────────────────────
	b.number("timeout", "Timeout of one login attempt in seconds, 0 for no limit (default 60)", func(c *Config) *int { return &c.Timeout })
	b.number("retry-count", "Number of retry attempts on failure (default 3)", func(c *Config) *int { return &c.RetryCount })
	b.number("retry-delay-ms", "Delay in milliseconds between retries (default 1500)", func(c *Config) *int { return &c.RetryDelayMs })
	b.text("log-level", "Log level: debug, info, warn, error (default info)", func(c *Config) *string { return &c.LogLevel })
	b.text("log-file", "Path to the JSON log file", func(c *Config) *string { return &c.LogFile })
	b.number("wait-after-submit-ms", "Milliseconds to wait after clicking submit", func(c *Config) *int { return &c.WaitAfterSubmitMs })
	b.number("poll-interval-ms", "Milliseconds between element visibility polls (default 250)", func(c *Config) *int { return &c.PollIntervalMs })

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(output, "Usage of webator:")
			fs.SetOutput(output)
			fs.PrintDefaults()
			return opts, err
		}
		return opts, fmt.Errorf("invalid arguments: %w", err)
	}
	if fs.NArg() > 0 {
		// Go stops parsing here. That used to go unnoticed, for example with
		// "--headless false"; it stays a warning so existing commands still run.
		fmt.Fprintf(output, "warning: ignoring everything from %q on (write booleans as --flag=false)\n", fs.Arg(0))
	}
	fs.Visit(func(f *flag.Flag) { opts.editConfig = opts.editConfig || f.Name == "edit-config" })
	if opts.version || opts.editConfig {
		return opts, nil
	}
	// Known early, so that errors in the config file are reported the right way.
	b.apply(&opts.cfg)

	if *passwordStdin && opts.configPath == "-" {
		return opts, errors.New("invalid arguments: --config - and --password-stdin both read standard input")
	}

	cfg, err := readConfig(&opts, stdin)
	if err != nil {
		return opts, fmt.Errorf("error loading config: %w", err)
	}
	for _, variable := range secretVariables {
		if value, ok := lookupEnv(variable.name); ok && value != "" {
			*variable.target(&cfg) = value
		}
	}
	b.apply(&cfg)
	if *passwordStdin {
		if cfg.PasswordValue, err = readLine(stdin); err != nil {
			return opts, fmt.Errorf("read password from standard input: %w", err)
		}
	}
	for _, assignment := range assignments {
		override, err := parseOverride(assignment)
		if err == nil {
			err = override.apply(&cfg)
		}
		if err != nil {
			return opts, fmt.Errorf("invalid arguments: %w", err)
		}
		cfg.overrides = append(cfg.overrides, override)
	}
	normalizeConfig(&cfg)
	opts.cfg = cfg
	if err := validateConfig(cfg); err != nil {
		return opts, fmt.Errorf("invalid configuration: %w", err)
	}
	opts.cfg.Destinations = filterDestinations(cfg.Destinations, splitTags(*tags))
	return opts, nil
}

func readConfig(opts *commandLine, stdin io.Reader) (Config, error) {
	if opts.configPath == "-" {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return defaultConfig(), err
		}
		return parseConfig(data)
	}
	if opts.configPath != "" {
		_, err := os.Stat(opts.configPath)
		opts.configMissing = errors.Is(err, os.ErrNotExist)
	}
	return loadConfig(opts.configPath)
}

// readLine reads one line without consuming anything after it, because the
// headless destination menu reads standard input as well.
func readLine(reader io.Reader) (string, error) {
	var line []byte
	buffer := make([]byte, 1)
	for {
		n, err := reader.Read(buffer)
		if n == 1 {
			if buffer[0] == '\n' {
				break
			}
			line = append(line, buffer[0])
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	text := strings.TrimSuffix(string(line), "\r")
	if text == "" {
		return "", errors.New("no input")
	}
	return text, nil
}

func splitTags(list string) []string {
	var tags []string
	for _, tag := range strings.Split(list, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

// configOverride is one --set key=value argument.
type configOverride struct {
	key, value string
}

func parseOverride(argument string) (configOverride, error) {
	key, value, found := strings.Cut(argument, "=")
	override := configOverride{key: strings.ReplaceAll(strings.TrimSpace(key), "-", "_"), value: value}
	if !found || override.key == "" {
		return override, errors.New("--set expects key=value")
	}
	return override, nil
}

// apply writes the value into the setting with the given JSON name. Text is
// taken literally, everything else is parsed as JSON. Errors never contain the
// value, since it may be a secret.
func (o configOverride) apply(cfg *Config) error {
	target := reflect.ValueOf(cfg).Elem()
	for i := 0; i < target.NumField(); i++ {
		if o.key == "" || strings.Split(target.Type().Field(i).Tag.Get("json"), ",")[0] != o.key {
			continue
		}
		field := target.Field(i)
		if field.Kind() == reflect.String {
			field.SetString(o.value)
			return nil
		}
		// Decode into a fresh value: decoding into the existing one would merge
		// lists and maps instead of replacing them.
		value := reflect.New(field.Type())
		decoder := json.NewDecoder(bytes.NewReader([]byte(o.value)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(value.Interface()); err != nil {
			return fmt.Errorf("--set %s: the value does not fit this setting", o.key)
		}
		field.Set(value.Elem())
		return nil
	}
	return fmt.Errorf("--set %s: unknown setting", o.key)
}

// checkConfig verifies every destination as if it had been chosen and returns
// a short summary.
func checkConfig(opts commandLine) (string, error) {
	if opts.configMissing {
		return "", fmt.Errorf("config file not found: %s", opts.configPath)
	}
	var notes strings.Builder
	check := func(name string, cfg Config) error {
		if cfg.AuthStartURL == "" {
			return fmt.Errorf("%s: auth_start_url is missing", name)
		}
		if cfg.Webview && len(cfg.AuthStages) > 0 {
			return fmt.Errorf("%s: auth_stages is not supported in webview mode", name)
		}
		if (cfg.AuthDoneURL == "") != (cfg.NavigateURL == "") {
			fmt.Fprintf(&notes, "\nNote for %s: full-auto mode needs both auth_done_url and navigate_url", name)
		}
		if err := validateStageCredentials(&cfg); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}

	if len(opts.cfg.Destinations) == 0 {
		if err := check("configuration", opts.cfg); err != nil {
			return "", err
		}
		return "Configuration is valid" + notes.String(), nil
	}
	var problems []error
	count := 0
	for _, entry := range buildPickerEntries(opts.cfg.Destinations) {
		if entry.isHeader {
			continue
		}
		count++
		cfg := opts.cfg
		applyDestination(&cfg, entry.parent, entry.url)
		problems = append(problems, check(fmt.Sprintf("%s / %s", entry.parent.Name, entry.label), cfg))
	}
	if err := errors.Join(problems...); err != nil {
		return "", err
	}
	return fmt.Sprintf("Configuration is valid, %d destination(s)", count) + notes.String(), nil
}

//go:embed FyneApp.toml
var appMetadata string

// appVersion returns the version from FyneApp.toml, which releases use as well.
func appVersion() string {
	if match := regexp.MustCompile(`(?m)^\s*Version\s*=\s*"([^"]+)"`).FindStringSubmatch(appMetadata); match != nil {
		return match[1]
	}
	return "unknown"
}
