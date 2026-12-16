package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// AuthStage is one step of a configurable login flow: one form (or one click)
// the browser shows before the next one appears.
//
// A stage starts once WaitFor and all of its fields are visible. Webator then
// fills the fields in order and clicks SubmitSelector. A stage without fields
// is a plain click, and a stage with only WaitFor is a plain wait.
type AuthStage struct {
	Name           string       `json:"name,omitempty"`
	WaitFor        string       `json:"wait_for,omitempty"`
	Fields         []StageField `json:"fields,omitempty"`
	SubmitSelector string       `json:"submit_selector,omitempty"`

	// Manual leaves the stage to the user: webator fills the fields that have a
	// value, focuses the first one that has none, and never submits.
	Manual bool `json:"manual,omitempty"`
	// Optional stages are skipped when a later stage shows up first, when login
	// is already complete, or when they do not appear within their timeout.
	Optional bool `json:"optional,omitempty"`

	TimeoutMs         int `json:"timeout_ms,omitempty"`
	WaitAfterSubmitMs int `json:"wait_after_submit_ms,omitempty"`
}

// StageField is one input of a stage. Value is literal text that may contain
// the placeholders {{username}}, {{password}} and {{totp}}.
type StageField struct {
	Selector string `json:"selector"`
	Value    string `json:"value,omitempty"`
}

const (
	placeholderUsername = "username"
	placeholderPassword = "password"
	placeholderTOTP     = "totp"
)

var placeholderPattern = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)

// stageLabel names a stage in logs, errors, and the status line.
func stageLabel(stage AuthStage, index int) string {
	if stage.Name != "" {
		return stage.Name
	}
	return fmt.Sprintf("Stage %d", index+1)
}

// validateStages checks the structure of a stage list. Whether the referenced
// credentials exist is checked by validateStageCredentials, because they may
// still come from the CLI or from a destination.
func validateStages(name string, stages []AuthStage) error {
	for i, stage := range stages {
		prefix := fmt.Sprintf("%s[%d]", name, i)
		if stage.WaitFor == "" && stage.SubmitSelector == "" && len(stage.Fields) == 0 {
			return fmt.Errorf("%s needs fields, submit_selector, or wait_for", prefix)
		}
		if stage.Manual && stage.SubmitSelector != "" {
			return fmt.Errorf("%s: a manual stage is submitted by the user, remove submit_selector", prefix)
		}
		if stage.TimeoutMs < 0 || stage.WaitAfterSubmitMs < 0 {
			return fmt.Errorf("%s: timeout_ms and wait_after_submit_ms must not be negative", prefix)
		}
		for j, field := range stage.Fields {
			if field.Selector == "" {
				return fmt.Errorf("%s.fields[%d].selector is required", prefix, j)
			}
			if field.Value == "" && !stage.Manual {
				return fmt.Errorf("%s.fields[%d].value is required unless the stage is manual", prefix, j)
			}
			for _, placeholder := range stagePlaceholders(field.Value) {
				switch placeholder {
				case placeholderUsername, placeholderPassword, placeholderTOTP:
				default:
					return fmt.Errorf("%s.fields[%d].value: unknown placeholder {{%s}}, use {{username}}, {{password}}, or {{totp}}", prefix, j, placeholder)
				}
			}
		}
	}
	return nil
}

// validateStageCredentials checks the effective configuration right before a
// login, so a missing secret fails at once instead of submitting a blank field.
func validateStageCredentials(cfg *Config) error {
	for i, stage := range cfg.AuthStages {
		label := stageLabel(stage, i)
		if stage.Manual && cfg.Headless {
			return fmt.Errorf("stage %q is manual and needs a visible browser, but headless is enabled", label)
		}
		for _, field := range stage.Fields {
			for _, placeholder := range stagePlaceholders(field.Value) {
				switch {
				case placeholder == placeholderUsername && cfg.UsernameValue == "":
					return fmt.Errorf("stage %q uses {{username}}, but username_value is empty", label)
				case placeholder == placeholderPassword && cfg.PasswordValue == "":
					return fmt.Errorf("stage %q uses {{password}}, but password_value is empty", label)
				case placeholder == placeholderTOTP && cfg.TOTPSecret == "":
					return fmt.Errorf("stage %q uses {{totp}}, but totp_secret is empty", label)
				}
			}
		}
	}
	return nil
}

// stagePlaceholders returns the placeholder names used in value, in order.
func stagePlaceholders(value string) []string {
	var names []string
	for _, match := range placeholderPattern.FindAllStringSubmatch(value, -1) {
		names = append(names, match[1])
	}
	return names
}

// expandStageValue replaces the placeholders in value. Inserted credentials are
// never expanded again, so a password may itself contain "{{".
func expandStageValue(value string, cfg *Config, totpCode func() (string, error)) (string, error) {
	var failures []error
	expanded := placeholderPattern.ReplaceAllStringFunc(value, func(match string) string {
		switch name := placeholderPattern.FindStringSubmatch(match)[1]; name {
		case placeholderUsername:
			return cfg.UsernameValue
		case placeholderPassword:
			return cfg.PasswordValue
		case placeholderTOTP:
			code, err := totpCode()
			if err != nil {
				failures = append(failures, err)
			}
			return code
		default:
			failures = append(failures, fmt.Errorf("unknown placeholder {{%s}}", name))
			return ""
		}
	})
	return expanded, errors.Join(failures...)
}

// stageValueIsSensitive reports whether value may contain a password. Literal
// text counts as well, since a second password has to be written that way.
func stageValueIsSensitive(value string) bool {
	for _, placeholder := range stagePlaceholders(value) {
		if placeholder == placeholderPassword {
			return true
		}
	}
	return hasLiteralText(value)
}

func hasLiteralText(value string) bool {
	return strings.TrimSpace(placeholderPattern.ReplaceAllString(value, "")) != ""
}

// redactStages returns a copy that is safe to log. Literal text may be a
// second password, so only values made up purely of placeholders are kept.
func redactStages(stages []AuthStage) []AuthStage {
	if stages == nil {
		return nil
	}
	redacted := append([]AuthStage{}, stages...)
	for i := range redacted {
		redacted[i].Fields = append([]StageField(nil), stages[i].Fields...)
		for j, field := range redacted[i].Fields {
			if hasLiteralText(field.Value) {
				redacted[i].Fields[j].Value = redactedSecret
			}
		}
	}
	return redacted
}
