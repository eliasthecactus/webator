package main

import "testing"

func TestValidateConfigJSONRejectsUnknownSetting(t *testing.T) {
	if err := validateConfigJSON([]byte(`{"auth_start_url":"https://example.com","unsupported_flag":true}`)); err == nil {
		t.Fatal("expected unsupported setting to be rejected")
	}
}

func TestValidateConfigRejectsDuplicateTags(t *testing.T) {
	cfg := defaultConfig()
	cfg.Destinations = []Destination{
		{Name: "One", Tag: "internal"},
		{Name: "Two", URLs: []DestinationURL{{Label: "Target", Tag: "INTERNAL"}}},
	}
	if err := validateConfig(cfg); err == nil {
		t.Fatal("expected duplicate tags to be rejected")
	}
}

func TestParseConfigDefaultsForEmptyValues(t *testing.T) {
	cfg, err := parseConfig([]byte(`{"poll_interval_ms":0,"totp_step":0,"log_level":"WARNING","comment":"x","comment_a":{"b":1},
		"destinations":[{"name":"A","comment_x":"y","urls":[{"label":"B","comment":"z"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PollIntervalMs != defaultPollIntervalMs || cfg.TOTPStep != 2 || cfg.LogLevel != "warn" {
		t.Fatalf("unexpected values: %d %d %q", cfg.PollIntervalMs, cfg.TOTPStep, cfg.LogLevel)
	}
	if len(cfg.Destinations) != 1 || len(cfg.Destinations[0].URLs) != 1 {
		t.Fatalf("destinations were lost: %+v", cfg.Destinations)
	}
}

func TestParseConfigRejectsInvalidInput(t *testing.T) {
	for _, data := range []string{``, `{`, `{} {}`, `{"timeout":"a"}`, `{"commend":"typo"}`, `{"retry_count":-1}`} {
		if _, err := parseConfig([]byte(data)); err == nil {
			t.Errorf("%s: expected an error", data)
		}
	}
}
