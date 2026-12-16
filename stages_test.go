package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestValidateStages(t *testing.T) {
	field := func(value string) []StageField { return []StageField{{Selector: "#a", Value: value}} }
	tests := []struct {
		name  string
		stage AuthStage
		want  string // part of the error, empty when valid
	}{
		{"form", AuthStage{Fields: field("{{ username }}"), SubmitSelector: "#go"}, ""},
		{"click only", AuthStage{SubmitSelector: "#go"}, ""},
		{"wait only", AuthStage{WaitFor: "#go"}, ""},
		{"manual with empty value", AuthStage{Manual: true, Fields: field("")}, ""},
		{"empty", AuthStage{Name: "x"}, "needs fields"},
		{"empty value", AuthStage{Fields: field("")}, "value is required"},
		{"missing selector", AuthStage{Fields: []StageField{{Value: "x"}}}, "selector is required"},
		{"unknown placeholder", AuthStage{Fields: field("{{passwort}}")}, "unknown placeholder"},
		{"manual with submit", AuthStage{Manual: true, SubmitSelector: "#go"}, "remove submit_selector"},
		{"negative timeout", AuthStage{SubmitSelector: "#go", TimeoutMs: -1}, "must not be negative"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateStages("auth_stages", []AuthStage{test.stage})
			if test.want == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("got %v, want an error containing %q", err, test.want)
			}
		})
	}
}

func TestValidateStageCredentials(t *testing.T) {
	stages := []AuthStage{{Fields: []StageField{{Selector: "#otp", Value: "{{totp}}"}}}}
	if err := validateStageCredentials(&Config{AuthStages: stages}); err == nil {
		t.Fatal("expected a missing totp_secret to be rejected")
	}
	if err := validateStageCredentials(&Config{AuthStages: stages, TOTPSecret: "JBSWY3DPEHPK3PXP"}); err != nil {
		t.Fatal(err)
	}
	if err := validateStageCredentials(&Config{Headless: true, AuthStages: []AuthStage{{Manual: true, WaitFor: "#x"}}}); err == nil {
		t.Fatal("expected a manual stage to be rejected in headless mode")
	}
}

func TestExpandStageValueDoesNotExpandCredentials(t *testing.T) {
	cfg := &Config{UsernameValue: "alice", PasswordValue: "{{username}}$1"}
	got, err := expandStageValue(`CORP\{{username}}:{{password}}`, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := `CORP\alice:{{username}}$1`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLoadConfigReadsStages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	write := func(content string) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"auth_stages":[{"name":"Code","fields":[{"selector":"#c","value":"{{totp}}"}],"submit_selector":"#go"}]}`)
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.AuthStages) != 1 || cfg.AuthStages[0].Fields[0].Value != "{{totp}}" {
		t.Fatalf("unexpected stages: %#v", cfg.AuthStages)
	}
	write(`{"auth_stages":[{"submit":"#go"}]}`)
	if _, err := loadConfig(path); err == nil {
		t.Fatal("expected a misspelled stage setting to be rejected")
	}
	write(`{"destinations":[{"name":"A","urls":[{"label":"B","auth_stages":[{}]}]}]}`)
	if _, err := loadConfig(path); err == nil {
		t.Fatal("expected an empty destination stage to be rejected")
	}
}

func TestExampleHorizonConfigIsValid(t *testing.T) {
	cfg, err := loadConfig("horizon-config.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.AuthStages) < 2 {
		t.Fatalf("expected at least two stages, got %d", len(cfg.AuthStages))
	}
}

func TestApplyDestinationMergesStages(t *testing.T) {
	root := []AuthStage{{Name: "root", WaitFor: "#r"}}
	category := []AuthStage{{Name: "category", WaitFor: "#c"}}
	url := []AuthStage{{Name: "url", WaitFor: "#u"}}
	tests := []struct {
		name                string
		category, url, want []AuthStage
	}{
		{"inherits root", nil, nil, root},
		{"category wins over root", category, nil, category},
		{"url wins over category", category, url, url},
		{"empty list disables stages", category, []AuthStage{}, []AuthStage{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := Config{AuthStages: root}
			applyDestination(&cfg, &Destination{AuthStages: test.category}, DestinationURL{AuthStages: test.url})
			if !reflect.DeepEqual(cfg.AuthStages, test.want) {
				t.Fatalf("got %#v, want %#v", cfg.AuthStages, test.want)
			}
		})
	}
}

func TestRedactedConfigHidesLiteralStageValues(t *testing.T) {
	stages := func(secret string) []AuthStage {
		return []AuthStage{{Fields: []StageField{{Selector: "#u", Value: "{{username}}"}, {Selector: "#p", Value: secret}}}}
	}
	cfg := &Config{
		AuthStages: stages("root-secret"),
		Destinations: []Destination{{
			AuthStages: stages("category-secret"),
			URLs:       []DestinationURL{{AuthStages: stages("url-secret{{totp}}")}},
		}},
	}
	rendered, err := redactedConfigJSON(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rendered, "-secret") {
		t.Fatalf("redacted config leaked a stage value: %s", rendered)
	}
	if strings.Count(rendered, "{{username}}") != 3 {
		t.Fatalf("expected placeholders to stay readable: %s", rendered)
	}
	if cfg.AuthStages[0].Fields[1].Value != "root-secret" {
		t.Fatal("redaction modified the live configuration")
	}
}

func TestConfigEditorKeepsStages(t *testing.T) {
	stages := []AuthStage{{Name: "Code", Fields: []StageField{{Selector: "#c", Value: "{{totp}}"}}, SubmitSelector: "#go"}}
	cfg := defaultConfig()
	cfg.AuthStages = stages
	cfg.Destinations = []Destination{{Name: "A", AuthStages: stages, URLs: []DestinationURL{{Label: "B", AuthStages: []AuthStage{}}}}}
	editor := &configEditor{enabled: map[string]bool{"auth_stages": true}, destinations: cfg.Destinations}
	data, err := editor.marshalEnabledConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded Config
	if err := json.Unmarshal(data, &reloaded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reloaded.AuthStages, stages) || !reflect.DeepEqual(reloaded.Destinations[0].AuthStages, stages) {
		t.Fatalf("stages were not preserved: %s", data)
	}
	if reloaded.Destinations[0].URLs[0].AuthStages == nil {
		t.Fatalf("explicit empty stage list was lost: %s", data)
	}
}
