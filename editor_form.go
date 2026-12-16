package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	formLabelWidth   = float32(250)
	formActionsWidth = float32(100)
)

// formRowLayout places a label, a field, and action buttons in columns that
// line up across all rows, whatever the text lengths are.
type formRowLayout struct{}

func (formRowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	height := float32(0)
	for _, object := range objects {
		height = fyne.Max(height, object.MinSize().Height)
	}
	return fyne.NewSize(formLabelWidth+formActionsWidth+260, height)
}

func (formRowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	padding := theme.Padding()
	place := func(object fyne.CanvasObject, x, width float32) {
		object.Move(fyne.NewPos(x, 0))
		object.Resize(fyne.NewSize(width, size.Height))
	}
	place(objects[0], 0, formLabelWidth)
	place(objects[1], formLabelWidth+padding, size.Width-formLabelWidth-formActionsWidth-2*padding)
	place(objects[2], size.Width-formActionsWidth, formActionsWidth)
}

// formRow shows one setting. reset and test are optional.
func formRow(window fyne.Window, label, help string, field fyne.CanvasObject, actions ...fyne.CanvasObject) fyne.CanvasObject {
	info := widget.NewButtonWithIcon("", theme.QuestionIcon(), func() {
		text := widget.NewLabel(help)
		text.Wrapping = fyne.TextWrapWord
		box := dialog.NewCustom(label, "OK", text, window)
		box.Resize(fyne.NewSize(460, 200))
		box.Show()
	})
	info.Importance = widget.LowImportance
	name := widget.NewLabel(label)
	name.Truncation = fyne.TextTruncateEllipsis
	return container.New(formRowLayout{},
		container.NewBorder(nil, nil, nil, info, name),
		field,
		container.NewHBox(actions...),
	)
}

// formSection groups rows under a heading.
func formSection(title, note string, rows ...fyne.CanvasObject) *fyne.Container {
	section := container.NewVBox(widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
	if note != "" {
		text := widget.NewLabel(note)
		text.Wrapping = fyne.TextWrapWord
		section.Add(text)
	}
	for _, row := range rows {
		section.Add(row)
	}
	section.Add(widget.NewSeparator())
	return section
}

func iconButton(icon fyne.Resource, tapped func()) *widget.Button {
	button := widget.NewButtonWithIcon("", icon, tapped)
	button.Importance = widget.LowImportance
	return button
}

// settingRow describes one root-level setting of the config editor.
type settingRow struct {
	key   string
	label string
	help  string
	field fyne.CanvasObject
}

// settingRowObject builds the row of a root-level setting. Changing the field
// puts the setting into the file; the reset button takes it out again and
// shows the default.
func (e *configEditor) settingRowObject(row settingRow) fyne.CanvasObject {
	var reset *widget.Button
	refresh := func() {
		if e.enabled[row.key] {
			reset.Show()
		} else {
			reset.Hide()
		}
	}
	reset = iconButton(theme.ContentUndoIcon(), func() {
		e.resetField(row)
		e.enabled[row.key] = false
		refresh()
	})
	onFieldChanged(row.field, func() {
		e.enabled[row.key] = !e.isCleared(row)
		refresh()
	})
	refresh()
	if field, ok := row.field.(*widget.Entry); ok {
		if number, ok := e.defaults[row.key].(float64); ok {
			field.SetPlaceHolder(fmt.Sprintf("Default: %v", number))
		}
	}

	var actions []fyne.CanvasObject
	if strings.HasSuffix(row.key, "_selector") {
		actions = append(actions, e.testButton(row.field.(*widget.Entry), func() Config { return Config{} }, e.setStatus))
	}
	return formRow(e.window, row.label, row.help+e.defaultHelp(row), row.field, append(actions, reset)...)
}

// isCleared reports whether the user emptied a field to get the default back.
// Text settings with a default, such as disable_features, can be set to "".
func (e *configEditor) isCleared(row settingRow) bool {
	field, ok := row.field.(*widget.Entry)
	if !ok || strings.TrimSpace(field.Text) != "" {
		return false
	}
	text, isText := e.defaults[row.key].(string)
	return !isText || text == ""
}

// onFieldChanged calls changed whenever the user or the program edits field.
func onFieldChanged(field fyne.CanvasObject, changed func()) {
	switch field := field.(type) {
	case *widget.Entry:
		field.OnChanged = func(string) { changed() }
	case *widget.Check:
		field.OnChanged = func(bool) { changed() }
	case *widget.Select:
		field.OnChanged = func(string) { changed() }
	}
}

// resetField shows the default value of a setting.
func (e *configEditor) resetField(row settingRow) {
	value := e.defaults[row.key]
	switch field := row.field.(type) {
	case *widget.Entry:
		if value == nil {
			value = ""
		}
		field.SetText(fmt.Sprint(value))
	case *widget.Check:
		active, _ := value.(bool)
		field.SetChecked(active != invertedSettings[row.key])
	case *widget.Select:
		switch {
		case row.key == "totp_step":
			field.SetSelected(totpStepLabel(defaultConfig().TOTPStep))
		case value == nil:
			field.SetSelected(triAuto)
		default:
			field.SetSelected(fmt.Sprint(value))
		}
	}
}

// invertedSettings are stored as "disable ..." but shown as "allow ...".
var invertedSettings = map[string]bool{
	"disable_context_menu": true, "disable_dev_tools": true, "disable_translate": true,
	"disable_pinch": true, "disable_touch_adjustment": true,
	"no_first_run": true, "no_default_browser_check": true,
}

func (e *configEditor) defaultHelp(row settingRow) string {
	value := e.defaults[row.key]
	if active, ok := value.(bool); ok {
		if active != invertedSettings[row.key] {
			return "\n\nDefault: on"
		}
		return "\n\nDefault: off"
	}
	if value == nil || value == "" {
		return "\n\nDefault: not set"
	}
	return fmt.Sprintf("\n\nDefault: %v", value)
}

// testButton checks the selector in field on the real login page. scope
// returns settings that take precedence over the root configuration.
func (e *configEditor) testButton(field *widget.Entry, scope func() Config, report func(string, bool)) fyne.CanvasObject {
	var button *widget.Button
	button = widget.NewButton("Test", func() {
		cfg, err := e.config()
		if err != nil {
			report(err.Error(), true)
			return
		}
		if url := scope().AuthStartURL; url != "" {
			cfg.AuthStartURL = url
		}
		if ignore := scope().IgnoreCertErrors; ignore {
			cfg.IgnoreCertErrors = true
		}
		selector := strings.TrimSpace(field.Text)
		button.Disable()
		report("Testing in the browser...", false)
		go func() {
			message, err := e.tester.test(cfg, selector)
			fyne.Do(func() {
				button.Enable()
				if err != nil {
					report("Selector test: "+err.Error(), true)
					return
				}
				report("Selector test: "+message, false)
			})
		}()
	})
	return button
}

const (
	totpStepBefore = "Together with the password"
	totpStepAfter  = "On the page after the password"
)

func totpStepLabel(step int) string {
	if step == 1 {
		return totpStepBefore
	}
	return totpStepAfter
}

func totpStepValue(label string) int {
	if label == totpStepBefore {
		return 1
	}
	return 2
}

// ── Destination and URL settings ─────────────────────────────────────────────

const inherited = "Inherited"

type scopedField struct {
	key, label, help, kind string
}

type scopedSection struct {
	title  string
	fields []scopedField
}

func scopedSections(url bool) []scopedSection {
	general := []scopedField{{"tag", "Tag", "Optional tag used by destination filtering.", "string"}}
	var addresses []scopedField
	if url {
		general = append([]scopedField{{"label", "Label", "Name shown in the destination picker.", "string"}}, general...)
		addresses = []scopedField{
			{"auth_start_url", "Auth start URL", "URL where this login begins.", "string"},
			{"auth_done_url", "Auth done URL", "URL substring that marks authentication complete.", "string"},
			{"navigate_url", "Navigate URL", "Target URL after login.", "string"},
		}
	} else {
		general = append([]scopedField{{"name", "Name", "Name shown in the destination picker.", "string"}}, general...)
	}
	sections := []scopedSection{{"General", append(general, addresses...)}}
	return append(sections,
		scopedSection{"Credentials", []scopedField{
			{"username_value", "Username", "Username or email to type.", "string"},
			{"password_value", "Password", "Password to type. It is saved in this config file.", "secret"},
			{"totp_secret", "TOTP secret", "Base32 secret used to generate MFA codes.", "secret"},
		}},
		scopedSection{"Login", []scopedField{
			{"auth_stages", "Login stages", "Ordered login pages for this selection. They replace the inherited stages as a whole and make the selectors below unnecessary. An empty list switches back to the simple login.", "stages"},
			{"username_selector", "Username selector", "CSS or XPath selector for the username input.", "selector"},
			{"password_selector", "Password selector", "CSS or XPath selector for the password input.", "selector"},
			{"submit_selector", "Submit selector", "Selector for the main submit button.", "selector"},
			{"totp_selector", "TOTP selector", "CSS or XPath selector for the MFA input.", "selector"},
			{"totp_step", "TOTP is asked for", "Whether the code is on the same page as the password or on the next one.", "totp-step"},
			{"totp_submit_selector", "TOTP submit selector", "Optional selector clicked after MFA on the next page.", "selector"},
			{"done_selector", "Done selector", "Selector whose appearance confirms login success.", "selector"},
			{"wait_after_submit_ms", "Wait after submit (ms)", "Extra delay after submit.", "int"},
			{"ignore_cert_errors", "Ignore certificate errors", "Override the root certificate-error behavior for this selection.", "bool"},
		}},
		scopedSection{"Window", []scopedField{
			{"kiosk", "Kiosk", "Override the root kiosk behavior.", "bool"},
			{"app_mode", "App mode", "Override whether Chrome hides its address bar and tabs.", "bool"},
			{"start_maximized", "Start maximized", "Override whether the app/browser starts maximized.", "bool"},
			{"incognito", "Incognito", "Override whether the browser uses a private session.", "bool"},
			{"kiosk_close_button", "Close button", "Override visibility of the injected Close button.", "bool"},
			{"kiosk_close_button_label", "Close button label", "Override the Close button label.", "string"},
			{"kiosk_close_button_position", "Close button position", "Corner for the Close button.", "position"},
			{"kiosk_close_button_swap_position", "Close button can be moved", "Allow hold/right-click to move Close to the opposite side.", "bool"},
			{"browser_controls", "Browser controls", "Override visibility of Back, Forward, and Refresh controls.", "bool"},
			{"browser_controls_position", "Controls position", "Corner for browser controls.", "position"},
			{"browser_controls_swap_position", "Controls can be moved", "Allow hold/right-click to move controls to the opposite side.", "bool"},
		}},
		scopedSection{"Permissions", []scopedField{
			{"disable_context_menu", "Context menu", "Enabled allows right-click context menus; disabled blocks them.", "bool"},
			{"disable_dev_tools", "Developer tools", "Enabled allows developer tools; disabled blocks them.", "bool"},
			{"disable_translate", "Translate prompts", "Enabled allows browser translation prompts; disabled blocks them.", "bool"},
			{"disable_pinch", "Pinch zoom", "Enabled allows pinch/zoom gestures; disabled blocks them.", "bool"},
			{"disable_touch_adjustment", "Touch adjustment UI", "Enabled allows browser touch adjustment UI; disabled blocks it.", "bool"},
			{"kiosk_printing", "Kiosk printing", "Override kiosk-friendly printing behavior.", "bool"},
			{"no_first_run", "First-run checks", "Enabled allows first-run checks; disabled skips them.", "bool"},
			{"no_default_browser_check", "Default browser check", "Enabled allows default-browser checks; disabled skips them.", "bool"},
		}},
	)
}

// openScopedEditor edits a destination or URL. Fields that are left empty or on
// "Inherited" are not written and fall back to the parent setting.
func (e *configEditor) openScopedEditor(title string, values map[string]json.RawMessage, sections []scopedSection, onSave func(map[string]json.RawMessage) error) {
	window := e.app.NewWindow("webator - " + title)
	status := widget.NewLabel("")
	status.Wrapping = fyne.TextWrapWord
	report := func(text string, isError bool) { showStatus(status, text, isError) }

	updated := map[string]json.RawMessage{}
	for key, value := range values {
		updated[key] = value
	}
	set := func(key string, value any) error {
		raw, err := json.Marshal(value)
		updated[key] = raw
		return err
	}
	var writes []func() error
	var startURL *widget.Entry
	scope := func() Config {
		if startURL == nil {
			return Config{}
		}
		return Config{AuthStartURL: strings.TrimSpace(startURL.Text)}
	}

	content := container.NewVBox()
	for _, section := range sections {
		var rows []fyne.CanvasObject
		for _, definition := range section.fields {
			key := definition.key
			raw := values[key]
			var field fyne.CanvasObject
			var actions []fyne.CanvasObject
			switch definition.kind {
			case "bool":
				choice := widget.NewSelect([]string{inherited, triEnabled, triDisabled}, nil)
				choice.SetSelected(inherited)
				var value *bool
				if json.Unmarshal(raw, &value) == nil && value != nil {
					choice.SetSelected(boolPtrToTriState(new(*value != invertedSettings[key])))
				}
				field = choice
				writes = append(writes, func() error {
					value := triStateToBoolPtr(choice.Selected)
					if value == nil {
						delete(updated, key)
						return nil
					}
					return set(key, *value != invertedSettings[key])
				})
			case "position", "totp-step":
				options := []string{inherited, "top-left", "top-right", "bottom-left", "bottom-right"}
				current := rawString(raw)
				if definition.kind == "totp-step" {
					options = []string{inherited, totpStepBefore, totpStepAfter}
					if raw != nil {
						current = totpStepLabel(mustInt(current))
					}
				}
				choice := widget.NewSelect(options, nil)
				choice.SetSelected(inherited)
				if raw != nil {
					choice.SetSelected(current)
				}
				field = choice
				writes = append(writes, func() error {
					switch {
					case choice.Selected == inherited || choice.Selected == "":
						delete(updated, key)
						return nil
					case definition.kind == "totp-step":
						return set(key, totpStepValue(choice.Selected))
					default:
						return set(key, choice.Selected)
					}
				})
			case "stages":
				var stages []AuthStage // nil means inherited
				if raw != nil {
					_ = json.Unmarshal(raw, &stages)
				}
				button := widget.NewButton("", nil)
				describe := func() {
					switch {
					case stages == nil:
						button.SetText(inherited + " - edit...")
					case len(stages) == 0:
						button.SetText("None, use the simple login - edit...")
					default:
						button.SetText(fmt.Sprintf("%d stage(s) - edit...", len(stages)))
					}
				}
				describe()
				button.OnTapped = func() {
					e.openStageWindow(definition.label, stages, scope, func(changed []AuthStage) {
						stages = append([]AuthStage{}, changed...)
						describe()
					})
				}
				field = button
				actions = append(actions, iconButton(theme.ContentUndoIcon(), func() {
					stages = nil
					describe()
				}))
				writes = append(writes, func() error {
					if stages == nil {
						delete(updated, key)
						return nil
					}
					return set(key, stages)
				})
			default:
				text := entry(rawString(raw))
				if definition.kind == "secret" {
					text = passwordEntry(rawString(raw))
				}
				if key != "name" && key != "label" && key != "tag" {
					text.SetPlaceHolder(inherited)
				}
				if key == "auth_start_url" {
					startURL = text
				}
				if definition.kind == "selector" {
					actions = append(actions, e.testButton(text, scope, report))
				}
				field = text
				writes = append(writes, func() error {
					if text.Text == "" {
						delete(updated, key)
						return nil
					}
					if definition.kind == "int" {
						value, err := parseOptionalInt(definition.label, text.Text)
						if err != nil {
							return err
						}
						return set(key, value)
					}
					return set(key, text.Text)
				})
			}
			rows = append(rows, formRow(window, definition.label, definition.help, field, actions...))
		}
		content.Add(formSection(section.title, "", rows...))
	}

	save := widget.NewButton("Apply", func() {
		for _, write := range writes {
			if err := write(); err != nil {
				dialog.ShowError(err, window)
				return
			}
		}
		if err := onSave(updated); err != nil {
			dialog.ShowError(err, window)
			return
		}
		window.Close()
	})
	save.Importance = widget.HighImportance
	window.SetContent(container.NewBorder(nil, container.NewVBox(status, save), nil, nil, container.NewVScroll(content)))
	window.Resize(fyne.NewSize(820, 700))
	window.Show()
}

func showStatus(label *widget.Label, text string, isError bool) {
	label.Importance = widget.SuccessImportance
	if isError {
		label.Importance = widget.DangerImportance
	}
	label.SetText(text)
}

func setEnabled(field fyne.Disableable, enabled bool) {
	if enabled {
		field.Enable()
	} else {
		field.Disable()
	}
}
