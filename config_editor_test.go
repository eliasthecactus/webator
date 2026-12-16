package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

func TestSplitCLIArgs(t *testing.T) {
	args, err := splitCLIArgs(`--debug --log-file "my log.json" --app-mode=false`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--debug", "--log-file", "my log.json", "--app-mode=false"}
	if len(args) != len(want) {
		t.Fatalf("got %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("got %v, want %v", args, want)
		}
	}
	if _, err := splitCLIArgs(`--log-file "unfinished`); err == nil {
		t.Fatal("expected an unclosed quote error")
	}
}

func TestConfigEditorSerializesDestinationsSparsely(t *testing.T) {
	cfg := defaultConfig()
	cfg.AuthStartURL = "https://example.com"
	cfg.Destinations = []Destination{{Name: "New Destination", Tag: "newdest"}}
	editor := &configEditor{enabled: map[string]bool{"auth_start_url": true, "destinations": true}, destinations: cfg.Destinations}
	data, err := editor.marshalEnabledConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Destinations []map[string]json.RawMessage `json:"destinations"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Destinations) != 1 {
		t.Fatalf("expected one destination, got %d", len(raw.Destinations))
	}
	if len(raw.Destinations[0]) != 2 || raw.Destinations[0]["name"] == nil || raw.Destinations[0]["tag"] == nil {
		t.Fatalf("expected only name and tag, got %s", data)
	}
}

func TestBuildLaunchArgs(t *testing.T) {
	args := buildLaunchArgs(launchOptions{
		AuthStartURL:    "https://example.com",
		Username:        "user@example.com",
		DestinationTags: "internal,admin",
		Headless:        triDisabled,
		Debug:           true,
	})
	want := []string{
		"--auth-start-url", "https://example.com",
		"--username-value", "user@example.com",
		"--destination-tags", "internal,admin",
		"--headless=false", "--debug",
	}
	if len(args) != len(want) {
		t.Fatalf("got %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("got %v, want %v", args, want)
		}
	}
}

// openEditor opens the config editor on a file with the given content.
func openEditor(t *testing.T, content string) *configEditor {
	t.Helper()
	path := writeConfig(t, content)
	cfg, enabled, err := loadEditorConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	a := test.NewTempApp(t)
	return newConfigEditor(a, path, cfg, false, enabled, "")
}

// savedSettings saves the editor and returns the settings in the file.
func savedSettings(t *testing.T, e *configEditor) map[string]any {
	t.Helper()
	e.save()
	if e.status.Importance == widget.DangerImportance {
		t.Fatalf("saving failed: %s", e.status.Text)
	}
	data, err := os.ReadFile(e.path)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	return settings
}

// findAll returns all objects of type T below root that are not hidden. The
// contents of inactive tabs count as visible.
func findAll[T fyne.CanvasObject](root fyne.CanvasObject) []T {
	var found []T
	var walk func(fyne.CanvasObject)
	children := func(objects []fyne.CanvasObject) {
		for _, object := range objects {
			if object != nil && object.Visible() {
				walk(object)
			}
		}
	}
	walk = func(object fyne.CanvasObject) {
		if match, ok := object.(T); ok {
			found = append(found, match)
		}
		switch object := object.(type) {
		case *fyne.Container:
			children(object.Objects)
		case *container.Scroll:
			children([]fyne.CanvasObject{object.Content})
		case *container.Split:
			children([]fyne.CanvasObject{object.Leading, object.Trailing})
		case *container.AppTabs:
			for _, tab := range object.Items {
				walk(tab.Content)
			}
		case *widget.Form:
			for _, item := range object.Items {
				children([]fyne.CanvasObject{item.Widget})
			}
		}
	}
	walk(root)
	return found
}

func tapButton(t *testing.T, root fyne.CanvasObject, text string) {
	t.Helper()
	for _, button := range findAll[*widget.Button](root) {
		if button.Text == text {
			test.Tap(button)
			return
		}
	}
	t.Fatalf("no button %q", text)
}

func newestWindow(e *configEditor) fyne.Window {
	windows := e.app.Driver().AllWindows()
	return windows[len(windows)-1]
}

func TestEditorKeepsFileUnchanged(t *testing.T) {
	for _, path := range []string{"config.json", "multi-config.json", "horizon-config.json"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data, err = stripConfigComments(data)
		if err != nil {
			t.Fatal(err)
		}
		e := openEditor(t, string(data))
		// Compare what webator makes of the files; empty settings may vanish.
		before, _ := loadConfig(e.path)
		savedSettings(t, e)
		after, err := loadConfig(e.path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for _, cfg := range []*Config{&before, &after} {
			if len(cfg.AuthStages) == 0 {
				cfg.AuthStages = nil
			}
			if len(cfg.WaitOverrides) == 0 {
				cfg.WaitOverrides = nil
			}
		}
		a, _ := json.Marshal(before)
		b, _ := json.Marshal(after)
		if string(a) != string(b) {
			t.Errorf("%s changed:\n%s\n%s", path, a, b)
		}
	}
}

func TestEditorWritesOnlyChangedSettings(t *testing.T) {
	e := openEditor(t, `{"auth_start_url":"https://a","retry_count":1}`)
	e.timeout.SetText("90")
	e.kiosk.SetChecked(true)
	e.disableDevTools.SetChecked(true) // shown as "allow"
	e.totpStep.SetSelected(totpStepBefore)
	e.kioskCloseButton.SetSelected(triDisabled)
	e.retryCount.SetText("") // emptied: back to the default
	e.waitFields["totp"].SetText("5000")
	want := map[string]any{
		"auth_start_url": "https://a", "timeout": 90.0, "kiosk": true, "disable_dev_tools": false,
		"totp_step": 1.0, "kiosk_close_button": false,
		"wait_overrides": map[string]any{"totp": map[string]any{"timeout_ms": 5000.0}},
	}
	if got := savedSettings(t, e); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestEditorResetsToDefault(t *testing.T) {
	e := openEditor(t, `{"auth_start_url":"https://a","timeout":5,"disable_pinch":false,"totp_step":1,"log_level":"debug","kiosk_close_button":true}`)
	resets := 0
	for _, button := range findAll[*widget.Button](e.window.Content()) {
		if button.Text == "" && button.Icon != nil && strings.Contains(button.Icon.Name(), "undo") {
			test.Tap(button)
			resets++
		}
	}
	if resets != 6 {
		t.Fatalf("%d reset buttons were visible, want 6", resets)
	}
	if got := savedSettings(t, e); len(got) != 0 {
		t.Fatalf("settings are left: %v", got)
	}
	if e.timeout.Text != "60" || e.disablePinch.Checked || e.totpStep.Selected != totpStepAfter || e.logLevel.Selected != "info" || e.kioskCloseButton.Selected != triAuto {
		t.Fatal("the defaults are not shown")
	}
}

func TestEditorReportsInvalidInput(t *testing.T) {
	e := openEditor(t, `{"auth_start_url":"https://a"}`)
	before, _ := os.ReadFile(e.path)
	for _, text := range []string{"abc", "-1"} {
		e.timeout.SetText(text)
		e.save()
		if e.status.Importance != widget.DangerImportance || !strings.Contains(e.status.Text, "timeout") {
			t.Errorf("%q: unexpected status %q", text, e.status.Text)
		}
	}
	if after, _ := os.ReadFile(e.path); string(after) != string(before) {
		t.Fatal("the file was changed")
	}
}

func TestEditorHidesSimpleLoginWhenStagesAreUsed(t *testing.T) {
	e := openEditor(t, `{"auth_start_url":"https://a","username_selector":"#u"}`)
	if !e.simpleLogin.Visible() || e.stagesNote.Visible() {
		t.Fatal("the simple login should be shown")
	}
	tapButton(t, e.window.Content(), "Add")
	window := newestWindow(e)
	entries := findAll[*widget.Entry](window.Content())
	entries[0].SetText("Only page") // name
	entries[2].SetText("#user")     // selector of the first field
	findAll[*widget.SelectEntry](window.Content())[0].SetText("{{username}}")
	tapButton(t, window.Content(), "Apply")
	if e.simpleLogin.Visible() || !e.stagesNote.Visible() {
		t.Fatal("the simple login should be hidden")
	}
	stages, _ := savedSettings(t, e)["auth_stages"].([]any)
	want := map[string]any{"name": "Only page", "fields": []any{map[string]any{"selector": "#user", "value": "{{username}}"}}}
	if len(stages) != 1 || !reflect.DeepEqual(stages[0], want) {
		t.Fatalf("unexpected stages: %v", stages)
	}

	e.stages.list.Select(0)
	tapButton(t, e.window.Content(), "Remove")
	settings := savedSettings(t, e)
	if !e.simpleLogin.Visible() || settings["auth_stages"] != nil || settings["username_selector"] != "#u" {
		t.Fatalf("the simple login should be back: %v", settings)
	}
}

func TestEditorOrdersStages(t *testing.T) {
	e := openEditor(t, `{"auth_stages":[{"name":"A","wait_for":"#a"},{"name":"B","wait_for":"#b"},{"name":"C","wait_for":"#c"}]}`)
	e.stages.list.Select(2)
	tapButton(t, e.window.Content(), "Up")
	tapButton(t, e.window.Content(), "Up")
	tapButton(t, e.window.Content(), "Up") // already at the top
	tapButton(t, e.window.Content(), "Down")
	names := ""
	for _, stage := range e.stages.stages {
		names += stage.Name
	}
	if names != "ACB" {
		t.Fatalf("got %s", names)
	}
}

func TestEditorDestinations(t *testing.T) {
	e := openEditor(t, `{"destinations":[{"name":"A","kiosk":true,"urls":[
		{"label":"One","auth_start_url":"https://one","disable_dev_tools":false,"totp_step":1,"auth_stages":[]},
		{"label":"Two","auth_start_url":"https://two"}]}]}`)

	// Applying without a change must not alter anything.
	before, _ := json.Marshal(e.destinations)
	e.openURLEditor(0, 0)
	tapButton(t, newestWindow(e).Content(), "Apply")
	e.openDestinationEditor(0)
	tapButton(t, newestWindow(e).Content(), "Apply")
	if after, _ := json.Marshal(e.destinations); string(after) != string(before) {
		t.Fatalf("got  %s\nwant %s", after, before)
	}

	e.openURLEditor(0, 1)
	window := newestWindow(e)
	entries := findAll[*widget.Entry](window.Content())
	entries[0].SetText("Zwei")
	entries[2].SetText("") // back to inherited
	selects := findAll[*widget.Select](window.Content())
	selects[0].SetSelected(totpStepBefore)
	tapButton(t, window.Content(), "Apply")
	if got := e.destinations[0].URLs[1]; got.Label != "Zwei" || got.AuthStartURL != "" || got.TOTPStep != 1 {
		t.Fatalf("unexpected URL: %+v", got)
	}

	tapButton(t, e.destinationsPane(), "Add URL")
	tapButton(t, e.destinationsPane(), "Remove URL")
	tapButton(t, e.destinationsPane(), "Add Destination")
	if len(e.destinations) != 2 || len(e.destinations[0].URLs) != 2 {
		t.Fatalf("unexpected destinations: %+v", e.destinations)
	}
	tapButton(t, e.destinationsPane(), "Remove Destination")
	if len(e.destinations) != 1 || e.destinations[0].Name != "A" {
		t.Fatalf("unexpected destinations: %+v", e.destinations)
	}
}

func TestLaunchSnapshotIsRemoved(t *testing.T) {
	snapshots := func(e *configEditor) []string {
		paths, _ := filepath.Glob(filepath.Join(filepath.Dir(e.path), ".*webator-launch-*"))
		return paths
	}
	e := openEditor(t, `{"auth_start_url":"https://a","password_value":"geheim"}`)
	e.timeout.SetText("90")
	if err := e.writeLaunchConfig(); err != nil {
		t.Fatal(err)
	}
	if len(snapshots(e)) != 1 {
		t.Fatal("no snapshot was written")
	}

	// After a crash, the next editor finds it and can continue.
	newer := time.Now().Add(time.Minute)
	if err := os.Chtimes(e.launchConfigPath, newer, newer); err != nil {
		t.Fatal(err)
	}
	found, err := findWorkingConfig(e.path)
	if err != nil || found != e.launchConfigPath {
		t.Fatalf("got %q, %v", found, err)
	}
	if cfg, _, err := loadEditorConfig(found); err != nil || cfg.Timeout != 90 {
		t.Fatalf("got %d, %v", cfg.Timeout, err)
	}

	savedSettings(t, e)
	if left := snapshots(e); len(left) != 0 {
		t.Fatalf("snapshots are left: %v", left)
	}

	// Leftovers of older versions are cleaned up.
	stale := filepath.Join(filepath.Dir(e.path), "."+filepath.Base(e.path)+".webator-launch-1.json")
	if err := os.WriteFile(stale, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stale, older, older); err != nil {
		t.Fatal(err)
	}
	if found, err := findWorkingConfig(e.path); err != nil || found != "" || len(snapshots(e)) != 0 {
		t.Fatalf("got %q, %v, left %v", found, err, snapshots(e))
	}
}

func TestLaunchKeepsSecretsOutOfTheArguments(t *testing.T) {
	cmd := launchCommand("webator", []byte(`{"timeout":7}`), []string{"--debug"}, launchSecrets("geheim", "BASE32"))
	if args := strings.Join(cmd.Args, " "); args != "webator --config - --debug" {
		t.Fatalf("unexpected arguments: %s", args)
	}
	if !slices.Contains(cmd.Env, "WEBATOR_PASSWORD=geheim") || !slices.Contains(cmd.Env, "WEBATOR_TOTP_SECRET=BASE32") {
		t.Fatal("the secrets are missing in the environment")
	}
	input, _ := io.ReadAll(cmd.Stdin)
	opts, _, err := parse(t, nil, string(input), cmd.Args[1:]...)
	if err != nil || opts.cfg.Timeout != 7 || !opts.debug {
		t.Fatalf("the child would not understand this: %v", err)
	}
}

func TestEditorSelectorTestButton(t *testing.T) {
	e := openEditor(t, `{"auth_start_url":"https://a"}`)
	var got string
	done := make(chan struct{})
	button := e.testButton(widget.NewEntry(), func() Config { return Config{} }, func(text string, isError bool) {
		if isError {
			got = text
			close(done)
		}
	}).(*widget.Button)
	test.Tap(button)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
	}
	if !strings.Contains(got, "enter a selector") {
		t.Fatalf("got %q", got)
	}
}
