package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// parse runs parseCommandLine with a fake environment and standard input.
func parse(t *testing.T, env map[string]string, stdin string, args ...string) (commandLine, string, error) {
	t.Helper()
	var output bytes.Buffer
	opts, err := parseCommandLine(args, func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}, strings.NewReader(stdin), &output)
	return opts, output.String(), err
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The flags of 1.5.2. Existing scripts and shortcuts rely on all of them.
var releasedFlags = map[string]string{
	"auth-start-url": "x", "auth-done-url": "x", "navigate-url": "x",
	"username-selector": "x", "username-value": "x", "password-selector": "x", "password-value": "x",
	"totp-secret": "x", "totp-selector": "x", "totp-submit-selector": "x", "totp-step": "1",
	"submit-selector": "x", "done-selector": "x", "browser-path": "x", "headless": "true",
	"viewport-width": "1", "viewport-height": "1", "user-agent": "x", "kiosk": "true",
	"kiosk-close-button": "true", "kiosk-close-button-label": "x", "kiosk-close-button-position": "top-left",
	"kiosk-close-button-swap-position": "true", "close-button": "true", "close-button-label": "x",
	"close-button-position": "top-left", "close-button-swap-position": "true",
	"browser-controls": "true", "browser-controls-position": "top-right", "browser-controls-swap-position": "true",
	"start-maximized": "true", "app-mode": "false", "webview": "true", "webview-title": "x", "incognito": "true",
	"disable-context-menu": "false", "disable-dev-tools": "false", "disable-translate": "false", "disable-pinch": "false",
	"overscroll-history-navigation": "1", "pull-to-refresh": "1", "disable-touch-adjustment": "false",
	"kiosk-printing": "false", "disable-features": "x", "edge-kiosk-type": "x", "no-first-run": "false",
	"no-default-browser-check": "false", "proxy": "x", "ignore-cert-errors": "true",
	"timeout": "1", "retry-count": "1", "retry-delay-ms": "1", "log-level": "debug", "log-file": "x",
	"wait-after-submit-ms": "1", "poll-interval-ms": "1",
}

func TestReleasedFlagsStillChangeTheConfig(t *testing.T) {
	unchanged, _, err := parse(t, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range releasedFlags {
		opts, _, err := parse(t, nil, "", "--"+name+"="+value)
		if err != nil {
			t.Errorf("--%s: %v", name, err)
			continue
		}
		if reflect.DeepEqual(opts.cfg, unchanged.cfg) {
			t.Errorf("--%s has no effect", name)
		}
	}
	for _, args := range [][]string{{"--debug"}, {"--config", "x.json"}, {"--destination-tags", "a,b"}, {"--edit-config", "x.json"}} {
		if _, _, err := parse(t, nil, "", args...); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestSettingPrecedence(t *testing.T) {
	path := writeConfig(t, `{"username_value":"file","password_value":"file","timeout":10}`)
	env := map[string]string{"WEBATOR_USERNAME": "env", "WEBATOR_PASSWORD": "env", "WEBATOR_TOTP_SECRET": "env"}

	opts, _, err := parse(t, env, "", "--config", path, "--username-value", "flag", "--timeout", "20", "--set", "timeout=30")
	if err != nil {
		t.Fatal(err)
	}
	cfg := opts.cfg
	if cfg.UsernameValue != "flag" || cfg.PasswordValue != "env" || cfg.TOTPSecret != "env" || cfg.Timeout != 30 {
		t.Fatalf("unexpected result: user=%q password=%q totp=%q timeout=%d", cfg.UsernameValue, cfg.PasswordValue, cfg.TOTPSecret, cfg.Timeout)
	}

	// An explicit false must win over true from the file, and the newer name
	// over its legacy alias whatever the order.
	path = writeConfig(t, `{"kiosk":true}`)
	opts, _, err = parse(t, nil, "", "--config", path, "--kiosk=false", "--close-button=false", "--kiosk-close-button")
	if err != nil {
		t.Fatal(err)
	}
	if opts.cfg.Kiosk || opts.cfg.KioskCloseButton == nil || *opts.cfg.KioskCloseButton {
		t.Fatalf("unexpected kiosk settings: %v %v", opts.cfg.Kiosk, opts.cfg.KioskCloseButton)
	}
}

func TestSetWinsOverDestinations(t *testing.T) {
	path := writeConfig(t, `{"destinations":[{"name":"A","username_value":"category","urls":[{"label":"B","username_value":"url","auth_start_url":"https://a"}]}]}`)
	for argument, want := range map[string]string{"--username-value=cli": "url", "--set=username_value=cli": "cli", "--set=username-value=a=b": "a=b"} {
		opts, _, err := parse(t, nil, "", "--config", path, argument)
		if err != nil {
			t.Fatal(err)
		}
		entry, _ := singleSelectableEntry(buildPickerEntries(opts.cfg.Destinations))
		applyDestination(&opts.cfg, entry.parent, entry.url)
		if opts.cfg.UsernameValue != want {
			t.Errorf("%s: got %q, want %q", argument, opts.cfg.UsernameValue, want)
		}
	}
}

func TestSetParsesEveryKind(t *testing.T) {
	opts, _, err := parse(t, nil, "", "--set", "kiosk=true", "--set", "kiosk_close_button=false",
		"--set", `auth_stages=[{"submit_selector":"#go"}]`, "--set", "done_selector=a[x='1']")
	if err != nil {
		t.Fatal(err)
	}
	cfg := opts.cfg
	if !cfg.Kiosk || cfg.KioskCloseButton == nil || *cfg.KioskCloseButton || len(cfg.AuthStages) != 1 || cfg.DoneSelector != "a[x='1']" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestInvalidArgumentsAreReportedWithoutValues(t *testing.T) {
	for _, args := range [][]string{
		{"--set", "password_valu=geheim"}, {"--set", "timeout=geheim"}, {"--set", "geheim"}, {"--set", "auth_stages=[{\"geheim\":1}]"},
		{"--nope"}, {"--totp-step", "9"}, {"--log-level", "nonsense"}, {"--poll-interval-ms", "-1"}, {"--timeout", "-1"},
		{"--close-button-position", "middle"}, {"--pull-to-refresh", "7"}, {"--config", "-", "--password-stdin"}, {"--password-stdin"},
	} {
		_, output, err := parse(t, nil, "", args...)
		if err == nil {
			t.Errorf("%v: expected an error", args)
			continue
		}
		if strings.Contains(err.Error()+output, "geheim") {
			t.Errorf("%v: the value leaked: %v %s", args, err, output)
		}
	}
}

func TestStandardInput(t *testing.T) {
	opts, _, err := parse(t, nil, "p ss=\"1\r\n2\n", "--password-stdin")
	if err != nil || opts.cfg.PasswordValue != "p ss=\"1" {
		t.Fatalf("got %q, %v", opts.cfg.PasswordValue, err)
	}
	// The destination menu reads the next line afterwards.
	reader := strings.NewReader("secret\n2\n")
	if _, err := readLine(reader); err != nil || reader.Len() != 2 {
		t.Fatalf("%d bytes left, %v", reader.Len(), err)
	}
	opts, _, err = parse(t, nil, `{"timeout":7}`, "--config", "-")
	if err != nil || opts.cfg.Timeout != 7 {
		t.Fatalf("got %d, %v", opts.cfg.Timeout, err)
	}
}

func TestStrayArgumentsOnlyWarn(t *testing.T) {
	opts, output, err := parse(t, nil, "", "--headless", "false")
	if err != nil || !opts.cfg.Headless || !strings.Contains(output, "ignoring") {
		t.Fatalf("headless=%v output=%q err=%v", opts.cfg.Headless, output, err)
	}
}

func TestHelpAndVersion(t *testing.T) {
	_, output, err := parse(t, nil, "", "--help")
	if !errors.Is(err, flag.ErrHelp) || !strings.Contains(output, "-check-config") {
		t.Fatalf("unexpected help: %v %q", err, output)
	}
	if opts, _, err := parse(t, nil, "", "--version"); err != nil || !opts.version {
		t.Fatalf("unexpected result: %v", err)
	}
	if version := appVersion(); strings.Count(version, ".") != 2 {
		t.Fatalf("unexpected version %q", version)
	}
}

func TestCheckConfig(t *testing.T) {
	tests := []struct {
		name, config, want string // want starts with ! for an expected error
	}{
		{"valid", `{"auth_start_url":"https://a"}`, "is valid"},
		{"no address", `{}`, "!auth_start_url is missing"},
		{"half full-auto", `{"auth_start_url":"https://a","auth_done_url":"https://b"}`, "needs both"},
		{"destinations", `{"destinations":[{"name":"A","urls":[{"label":"B","auth_start_url":"https://a"},{"label":"C"}]}]}`, "!A / C: auth_start_url is missing"},
		{"missing secret", `{"auth_start_url":"https://a","auth_stages":[{"fields":[{"selector":"#o","value":"{{totp}}"}]}]}`, "!totp_secret is empty"},
		{"webview stages", `{"auth_start_url":"https://a","webview":true,"auth_stages":[{"wait_for":"#o"}]}`, "!not supported in webview"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts, _, err := parse(t, nil, "", "--check-config", "--config", writeConfig(t, test.config))
			if err != nil {
				t.Fatal(err)
			}
			summary, err := checkConfig(opts)
			want, wantError := strings.CutPrefix(test.want, "!")
			if wantError != (err != nil) {
				t.Fatalf("summary %q, error %v", summary, err)
			}
			if err != nil {
				summary = err.Error()
			}
			if !strings.Contains(summary, want) {
				t.Fatalf("got %q, want %q", summary, want)
			}
		})
	}
	opts, _, _ := parse(t, nil, "", "--check-config", "--config", filepath.Join(t.TempDir(), "missing.json"))
	if _, err := checkConfig(opts); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unexpected result: %v", err)
	}
}

func TestSampleConfigsAreValid(t *testing.T) {
	for _, path := range []string{"config.json", "multi-config.json", "horizon-config.json"} {
		opts, _, err := parse(t, nil, "", "--config", path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		if _, err := checkConfig(opts); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}
