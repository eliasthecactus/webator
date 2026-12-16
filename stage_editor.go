package main

import (
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// stageListEditor edits an ordered list of login stages. It is used for the
// root configuration as well as for destinations and their URLs.
type stageListEditor struct {
	app      fyne.App
	window   fyne.Window
	stages   []AuthStage
	selected int
	list     *widget.List
	onChange func()
	// testButton builds the button that checks a selector on the real page.
	testButton func(field *widget.Entry, report func(string, bool)) fyne.CanvasObject
}

func newStageListEditor(a fyne.App, window fyne.Window, stages []AuthStage, onChange func()) *stageListEditor {
	s := &stageListEditor{
		app:      a,
		window:   window,
		stages:   append([]AuthStage(nil), stages...),
		selected: -1,
		onChange: onChange,
	}
	s.list = widget.NewList(
		func() int { return len(s.stages) },
		func() fyne.CanvasObject {
			return container.NewVBox(
				widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
				widget.NewLabel(""),
			)
		},
		func(id widget.ListItemID, object fyne.CanvasObject) {
			row := object.(*fyne.Container)
			row.Objects[0].(*widget.Label).SetText(fmt.Sprintf("%d. %s", id+1, stageLabel(s.stages[id], id)))
			row.Objects[1].(*widget.Label).SetText(stageSummary(s.stages[id]))
		},
	)
	s.list.OnSelected = func(id widget.ListItemID) { s.selected = id }
	s.list.OnUnselected = func(widget.ListItemID) { s.selected = -1 }
	return s
}

func (s *stageListEditor) content() fyne.CanvasObject {
	intro := widget.NewLabel("Stages run from top to bottom, one per login page. Use them when the login is not simply username, password and code. Without stages, webator uses the simple login.")
	intro.Wrapping = fyne.TextWrapWord

	add := widget.NewButtonWithIcon("Add", theme.ContentAddIcon(), func() {
		s.edit(AuthStage{Fields: []StageField{{}}}, func(stage AuthStage) {
			s.stages = append(s.stages, stage)
			s.changed(len(s.stages) - 1)
		})
	})
	edit := widget.NewButtonWithIcon("Edit", theme.DocumentCreateIcon(), func() {
		index := s.selected
		if !s.valid(index) {
			return
		}
		s.edit(s.stages[index], func(stage AuthStage) {
			if s.valid(index) {
				s.stages[index] = stage
				s.changed(index)
			}
		})
	})
	remove := widget.NewButtonWithIcon("Remove", theme.DeleteIcon(), func() {
		if !s.valid(s.selected) {
			return
		}
		index := s.selected
		s.stages = append(s.stages[:index], s.stages[index+1:]...)
		s.changed(min(index, len(s.stages)-1))
	})
	up := widget.NewButtonWithIcon("Up", theme.MoveUpIcon(), func() { s.move(-1) })
	down := widget.NewButtonWithIcon("Down", theme.MoveDownIcon(), func() { s.move(1) })

	return container.NewBorder(
		container.NewVBox(intro, container.NewGridWithColumns(5, add, edit, remove, up, down)),
		nil, nil, nil, s.list,
	)
}

func (s *stageListEditor) valid(index int) bool {
	return index >= 0 && index < len(s.stages)
}

func (s *stageListEditor) move(offset int) {
	from, to := s.selected, s.selected+offset
	if !s.valid(from) || !s.valid(to) {
		return
	}
	s.stages[from], s.stages[to] = s.stages[to], s.stages[from]
	s.changed(to)
}

// changed redraws the list, selects index, and notifies the owner.
func (s *stageListEditor) changed(index int) {
	s.list.UnselectAll()
	s.list.Refresh()
	if s.valid(index) {
		s.list.Select(index)
	}
	if s.onChange != nil {
		s.onChange()
	}
}

// stageSummary describes a stage in one line without showing literal values.
func stageSummary(stage AuthStage) string {
	var parts []string
	for _, field := range stage.Fields {
		value := "typed by user"
		if field.Value != "" {
			value = "fixed text"
			if names := stagePlaceholders(field.Value); len(names) > 0 {
				value = strings.Join(names, " + ")
			}
		}
		parts = append(parts, field.Selector+" = "+value)
	}
	if stage.SubmitSelector != "" {
		parts = append(parts, "click "+stage.SubmitSelector)
	}
	if len(parts) == 0 && stage.WaitFor != "" {
		parts = append(parts, "wait for "+stage.WaitFor)
	}
	summary := strings.Join(parts, ", ")
	if stage.Optional {
		summary += " (optional)"
	}
	if stage.Manual {
		summary += " (manual)"
	}
	return summary
}

// stageFieldRow holds the widgets of one field while a stage is being edited.
type stageFieldRow struct {
	selector *widget.Entry
	value    *widget.SelectEntry
}

func (s *stageListEditor) edit(stage AuthStage, onSave func(AuthStage)) {
	window := s.app.NewWindow("webator - Login stage")

	name := entry(stage.Name)
	name.SetPlaceHolder("For example: RADIUS code")
	waitFor := entry(stage.WaitFor)
	waitFor.SetPlaceHolder("Optional, only needed when two pages look alike")
	submit := entry(stage.SubmitSelector)
	submit.SetPlaceHolder("CSS or XPath selector of the button")
	timeout := entry(optionalInt(stage.TimeoutMs))
	timeout.SetPlaceHolder("Default: global timeout, or 10000 for optional stages")
	pause := entry(optionalInt(stage.WaitAfterSubmitMs))
	pause.SetPlaceHolder("Default: wait_after_submit_ms")
	optional := check("Skip this stage when it does not appear", stage.Optional)
	manual := widget.NewCheck("I complete and submit this page myself", func(active bool) {
		setEnabled(submit, !active)
	})
	manual.SetChecked(stage.Manual)
	setEnabled(submit, !stage.Manual)

	status := widget.NewLabel("")
	status.Wrapping = fyne.TextWrapWord
	withTest := func(field *widget.Entry) fyne.CanvasObject {
		if s.testButton == nil {
			return field
		}
		button := s.testButton(field, func(text string, isError bool) { showStatus(status, text, isError) })
		return container.NewBorder(nil, nil, nil, button, field)
	}

	var rows []*stageFieldRow
	fields := container.NewVBox()
	var redraw func()
	addRow := func(field StageField) {
		row := &stageFieldRow{
			selector: entry(field.Selector),
			value:    widget.NewSelectEntry([]string{"{{username}}", "{{password}}", "{{totp}}"}),
		}
		row.selector.SetPlaceHolder("CSS or XPath selector")
		row.value.SetPlaceHolder("Placeholder or text")
		row.value.SetText(field.Value)
		rows = append(rows, row)
	}
	redraw = func() {
		fields.RemoveAll()
		for i, row := range rows {
			i := i
			remove := widget.NewButtonWithIcon("", theme.DeleteIcon(), func() {
				rows = append(rows[:i], rows[i+1:]...)
				redraw()
			})
			fields.Add(container.NewBorder(nil, nil, nil, remove, container.NewGridWithColumns(2, withTest(row.selector), row.value)))
		}
	}
	for _, field := range stage.Fields {
		addRow(field)
	}
	redraw()
	addField := widget.NewButtonWithIcon("Add field", theme.ContentAddIcon(), func() {
		addRow(StageField{})
		redraw()
	})

	hint := widget.NewLabel("Fields are filled from top to bottom. {{username}}, {{password}} and {{totp}} insert the configured credentials. In a manual stage, leave the value empty for anything you type yourself. Without fields, the stage only clicks the button.")
	hint.Wrapping = fyne.TextWrapWord

	save := widget.NewButton("Apply", func() {
		updated := AuthStage{
			Name:     strings.TrimSpace(name.Text),
			WaitFor:  strings.TrimSpace(waitFor.Text),
			Manual:   manual.Checked,
			Optional: optional.Checked,
		}
		if !manual.Checked {
			updated.SubmitSelector = strings.TrimSpace(submit.Text)
		}
		for _, row := range rows {
			field := StageField{Selector: strings.TrimSpace(row.selector.Text), Value: row.value.Text}
			if field != (StageField{}) {
				updated.Fields = append(updated.Fields, field)
			}
		}
		var err error
		if updated.TimeoutMs, err = parseOptionalInt("Timeout ms", timeout.Text); err != nil {
			dialog.ShowError(err, window)
			return
		}
		if updated.WaitAfterSubmitMs, err = parseOptionalInt("Wait after submit ms", pause.Text); err != nil {
			dialog.ShowError(err, window)
			return
		}
		if err := validateStages("stage", []AuthStage{updated}); err != nil {
			dialog.ShowError(err, window)
			return
		}
		onSave(updated)
		window.Close()
	})
	save.Importance = widget.HighImportance

	window.SetContent(container.NewBorder(nil, container.NewVBox(status, save), nil, nil, container.NewVScroll(container.NewVBox(
		widget.NewForm(
			widget.NewFormItem("Name", name),
			widget.NewFormItem("Wait for", withTest(waitFor)),
		),
		widget.NewLabelWithStyle("Fields", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		hint,
		fields,
		addField,
		widget.NewSeparator(),
		widget.NewForm(
			widget.NewFormItem("Submit selector", withTest(submit)),
			widget.NewFormItem("Manual", manual),
			widget.NewFormItem("Optional", optional),
			widget.NewFormItem("Timeout ms", timeout),
			widget.NewFormItem("Wait after submit ms", pause),
		),
	))))
	window.Resize(fyne.NewSize(720, 620))
	window.Show()
}

func optionalInt(value int) string {
	if value == 0 {
		return ""
	}
	return strconv.Itoa(value)
}

func parseOptionalInt(name, value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number", name)
	}
	return parsed, nil
}

// openStageWindow edits the stages of a destination or URL in its own window.
func (e *configEditor) openStageWindow(title string, stages []AuthStage, scope func() Config, onSave func([]AuthStage)) {
	window := e.app.NewWindow("webator - " + title)
	editor := newStageListEditor(e.app, window, stages, nil)
	editor.testButton = func(field *widget.Entry, report func(string, bool)) fyne.CanvasObject {
		return e.testButton(field, scope, report)
	}
	done := widget.NewButton("Apply", func() {
		onSave(editor.stages)
		window.Close()
	})
	done.Importance = widget.HighImportance
	window.SetContent(container.NewBorder(nil, done, nil, nil, editor.content()))
	window.Resize(fyne.NewSize(720, 480))
	window.Show()
}
