package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

const (
	triAuto     = "Auto"
	triEnabled  = "Enabled"
	triDisabled = "Disabled"
)

func runConfigEditor(path string) error {
	if path == "" {
		return errors.New("--edit-config requires a file path")
	}

	cleanPath, err := filepath.Abs(path)
	if err != nil {
		return err
	}

	parent := filepath.Dir(cleanPath)
	info, err := os.Stat(parent)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("path does not exist: %s", parent)
		}
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("path is not a directory: %s", parent)
	}

	exists := true
	if _, err := os.Stat(cleanPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			exists = false
		} else {
			return err
		}
	}

	cfg := defaultConfig()
	// The start URL is the only root-level setting required for a runnable
	// configuration. Every optional setting starts disabled in a new file.
	enabled := map[string]bool{"auth_start_url": !exists}
	if exists {
		loaded, loadedEnabled, err := loadEditorConfig(cleanPath)
		if err != nil {
			return err
		}
		cfg, enabled = loaded, loadedEnabled
	}

	workingPath, err := findWorkingConfig(cleanPath)
	if err != nil {
		return err
	}
	a := app.NewWithID("ch.eliasthecactus.webator.config-editor")
	newConfigEditor(a, cleanPath, cfg, !exists, enabled, workingPath).run()
	return nil
}

func loadEditorConfig(path string) (Config, map[string]bool, error) {
	cfg, err := loadConfig(path)
	if err != nil {
		return Config{}, nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return Config{}, nil, err
	}
	enabled := make(map[string]bool, len(raw))
	for key := range raw {
		enabled[key] = true
	}
	return cfg, enabled, nil
}

func findWorkingConfig(configPath string) (string, error) {
	pattern := filepath.Join(filepath.Dir(configPath), "."+filepath.Base(configPath)+".webator-launch-*.json")
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return "", err
	}
	configModTime := time.Time{}
	if configInfo, err := os.Stat(configPath); err == nil {
		configModTime = configInfo.ModTime()
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var newest string
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if !info.ModTime().After(configModTime) {
			// Outdated leftover of an earlier session. It may contain secrets.
			_ = os.Remove(path)
			continue
		}
		if newest == "" {
			newest = path
			continue
		}
		newestInfo, err := os.Stat(newest)
		if err == nil && info.ModTime().After(newestInfo.ModTime()) {
			newest = path
		}
	}
	return newest, nil
}

type configEditor struct {
	app         fyne.App
	window      fyne.Window
	path        string
	missingFile bool
	workingPath string
	savedState  []byte
	enabled     map[string]bool
	defaults    map[string]interface{}

	authStartURL *widget.Entry
	authDoneURL  *widget.Entry
	navigateURL  *widget.Entry

	usernameSelector *widget.Entry
	usernameValue    *widget.Entry
	passwordSelector *widget.Entry
	passwordValue    *widget.Entry

	totpSecret         *widget.Entry
	totpSelector       *widget.Entry
	totpSubmitSelector *widget.Entry
	totpStep           *widget.Select

	submitSelector    *widget.Entry
	doneSelector      *widget.Entry
	waitAfterSubmitMs *widget.Entry

	headless                     *widget.Check
	appMode                      *widget.Check
	kiosk                        *widget.Check
	kioskCloseButton             *widget.Select
	kioskCloseButtonLabel        *widget.Entry
	kioskCloseButtonPosition     *widget.Select
	kioskCloseButtonSwapPosition *widget.Check
	browserControls              *widget.Check
	browserControlsPosition      *widget.Select
	browserControlsSwapPosition  *widget.Check
	startMaximized               *widget.Check
	webview                      *widget.Check
	webviewTitle                 *widget.Entry
	incognito                    *widget.Check
	disableContextMenu           *widget.Check
	disableDevTools              *widget.Check
	disableTranslate             *widget.Check
	disablePinch                 *widget.Check
	disableTouchAdjustment       *widget.Check
	kioskPrinting                *widget.Check
	noFirstRun                   *widget.Check
	noDefaultBrowserCheck        *widget.Check

	browserPath                 *widget.Entry
	viewportWidth               *widget.Entry
	viewportHeight              *widget.Entry
	userAgent                   *widget.Entry
	disableFeatures             *widget.Entry
	edgeKioskType               *widget.Entry
	overscrollHistoryNavigation *widget.Entry
	pullToRefresh               *widget.Entry

	proxy            *widget.Entry
	ignoreCertErrors *widget.Check

	timeout      *widget.Entry
	retryCount   *widget.Entry
	retryDelayMs *widget.Entry
	pollInterval *widget.Entry

	logLevel *widget.Select
	logFile  *widget.Entry

	launchAuthStartURL, launchUsername, launchPassword, launchTOTPSecret, launchDestinationTags, launchExtra string
	launchHeadless                                                                                           string
	launchDebug                                                                                              bool
	launchConfigPath                                                                                         string

	destinations []Destination
	selectedDest int
	selectedURL  int
	destList     *widget.List
	urlList      *widget.List

	// waitOverrides keeps the loaded overrides; waitFields edits the known ones.
	waitOverrides map[string]WaitOverride
	waitFields    map[string]*widget.Entry

	simpleLogin *fyne.Container // selectors that login stages make unnecessary
	stagesNote  *widget.Label
	tester      *selectorTester
	stages      *stageListEditor

	status *widget.Label
}

func newConfigEditor(a fyne.App, path string, cfg Config, missingFile bool, enabled map[string]bool, workingPath string) *configEditor {
	icon := fyne.NewStaticResource("icon.png", iconBytes)
	a.SetIcon(icon)

	e := &configEditor{
		app:         a,
		path:        path,
		missingFile: missingFile,
		workingPath: workingPath,
		status:      widget.NewLabel(""),
		tester:      newSelectorTester(),
	}
	e.status.Wrapping = fyne.TextWrapWord
	defaultData, _ := json.Marshal(defaultConfig())
	_ = json.Unmarshal(defaultData, &e.defaults)
	e.window = a.NewWindow("webator - Config Editor")
	e.window.SetIcon(icon)
	e.window.SetCloseIntercept(e.requestClose)
	e.window.Resize(fyne.NewSize(900, 720))
	e.load(cfg, enabled)
	return e
}

// load fills the editor with cfg. enabled lists the settings that are present
// in the file.
func (e *configEditor) load(cfg Config, enabled map[string]bool) {
	e.enabled = enabled
	e.authStartURL = entry(cfg.AuthStartURL)
	e.authDoneURL = entry(cfg.AuthDoneURL)
	e.navigateURL = entry(cfg.NavigateURL)
	e.usernameSelector = entry(cfg.UsernameSelector)
	e.usernameValue = entry(cfg.UsernameValue)
	e.passwordSelector = entry(cfg.PasswordSelector)
	e.passwordValue = passwordEntry(cfg.PasswordValue)
	e.totpSecret = passwordEntry(cfg.TOTPSecret)
	e.totpSelector = entry(cfg.TOTPSelector)
	e.totpSubmitSelector = entry(cfg.TOTPSubmitSelector)
	e.totpStep = widget.NewSelect([]string{totpStepBefore, totpStepAfter}, nil)
	e.totpStep.SetSelected(totpStepLabel(cfg.TOTPStep))
	e.submitSelector = entry(cfg.SubmitSelector)
	e.doneSelector = entry(cfg.DoneSelector)
	e.waitAfterSubmitMs = entry(strconv.Itoa(cfg.WaitAfterSubmitMs))

	e.headless = check("Run headless", cfg.Headless)
	e.appMode = check("App mode", cfg.AppMode)
	e.kiosk = check("Kiosk", cfg.Kiosk)
	e.kioskCloseButton = widget.NewSelect([]string{triAuto, triEnabled, triDisabled}, nil)
	e.kioskCloseButton.SetSelected(boolPtrToTriState(cfg.KioskCloseButton))
	e.kioskCloseButtonLabel = entry(kioskCloseButtonLabel(&cfg))
	e.kioskCloseButtonPosition = positionSelect(cfg.KioskCloseButtonPosition, "top-right")
	e.kioskCloseButtonSwapPosition = check("Allow position swap", cfg.KioskCloseButtonSwapPosition)
	e.browserControls = check("Show browser controls", cfg.BrowserControls)
	e.browserControlsPosition = positionSelect(cfg.BrowserControlsPosition, "top-left")
	e.browserControlsSwapPosition = check("Allow position swap", cfg.BrowserControlsSwapPosition)
	e.startMaximized = check("Start maximized", cfg.StartMaximized)
	e.webview = check("Embedded webview", cfg.Webview)
	e.webviewTitle = entry(cfg.WebviewTitle)
	e.incognito = check("Incognito", cfg.Incognito)
	e.disableContextMenu = check("Allow context menu", !cfg.DisableContextMenu)
	e.disableDevTools = check("Allow developer tools", !cfg.DisableDevTools)
	e.disableTranslate = check("Allow translate prompts", !cfg.DisableTranslate)
	e.disablePinch = check("Allow pinch zoom", !cfg.DisablePinch)
	e.disableTouchAdjustment = check("Allow touch adjustment UI", !cfg.DisableTouchAdjustment)
	e.kioskPrinting = check("Kiosk printing", cfg.KioskPrinting)
	e.noFirstRun = check("Run first-run checks", !cfg.NoFirstRun)
	e.noDefaultBrowserCheck = check("Run default browser check", !cfg.NoDefaultBrowserCheck)

	e.browserPath = entry(cfg.BrowserPath)
	e.viewportWidth = entry(strconv.Itoa(cfg.ViewportWidth))
	e.viewportHeight = entry(strconv.Itoa(cfg.ViewportHeight))
	e.userAgent = entry(cfg.UserAgent)
	e.disableFeatures = entry(cfg.DisableFeatures)
	e.edgeKioskType = entry(cfg.EdgeKioskType)
	e.overscrollHistoryNavigation = entry(strconv.Itoa(cfg.OverscrollHistoryNavigation))
	e.pullToRefresh = entry(strconv.Itoa(cfg.PullToRefresh))

	e.proxy = entry(cfg.Proxy)
	e.ignoreCertErrors = check("Ignore certificate errors", cfg.IgnoreCertErrors)

	e.timeout = entry(strconv.Itoa(cfg.Timeout))
	e.retryCount = entry(strconv.Itoa(cfg.RetryCount))
	e.retryDelayMs = entry(strconv.Itoa(cfg.RetryDelayMs))
	e.pollInterval = entry(strconv.Itoa(cfg.PollIntervalMs))

	e.logLevel = widget.NewSelect([]string{"debug", "info", "warn", "error"}, nil)
	e.logLevel.SetSelected(cfg.LogLevel)
	e.logFile = entry(cfg.LogFile)

	e.destinations = append([]Destination(nil), cfg.Destinations...)
	e.selectedDest = -1
	e.selectedURL = -1
	e.waitOverrides = cfg.WaitOverrides
	e.waitFields = map[string]*widget.Entry{}
	for _, name := range waitOverrideNames {
		e.waitFields[name] = entry(optionalInt(cfg.WaitOverrides[name].TimeoutMs))
		e.waitFields[name].SetPlaceHolder("Same as timeout")
	}
	e.stages = newStageListEditor(e.app, e.window, cfg.AuthStages, e.stagesChanged)
	e.stages.testButton = func(field *widget.Entry, report func(string, bool)) fyne.CanvasObject {
		return e.testButton(field, func() Config { return Config{} }, report)
	}

	e.initDestinationLists()
	e.window.SetContent(e.content())
	e.stagesChanged()
	e.markSaved()
}

func (e *configEditor) run() {
	e.window.Show()
	if e.workingPath != "" {
		e.askRestoreWork()
	} else if e.missingFile {
		e.askCreate()
	}
	e.app.Run()
	e.tester.close()
	e.removeLaunchConfig()
}

func (e *configEditor) askCreate() {
	dialog.ShowConfirm(
		"Create config file?",
		fmt.Sprintf("%s does not exist. Create it when you save?", e.path),
		func(ok bool) {
			if !ok {
				e.app.Quit()
			}
		},
		e.window,
	)
}

func (e *configEditor) askRestoreWork() {
	dialog.ShowConfirm(
		"Continue previous work?",
		"A newer unsaved launch snapshot was found for this config. Load it and continue editing from that state?",
		func(ok bool) {
			if ok {
				cfg, enabled, err := loadEditorConfig(e.workingPath)
				if err != nil {
					e.setStatus(fmt.Sprintf("could not restore: %v", err), true)
					return
				}
				saved := e.savedState
				e.load(cfg, enabled)
				e.savedState = saved // the restored changes are not saved yet
				// Keep the only copy on disk until it is saved or discarded.
				e.launchConfigPath = e.workingPath
				return
			}
			_ = os.Remove(e.workingPath)
		},
		e.window,
	)
}

func (e *configEditor) content() fyne.CanvasObject {
	header := container.NewBorder(nil, nil,
		widget.NewLabel("File"),
		nil,
		widget.NewLabel(e.path),
	)

	tabs := container.NewAppTabs(
		container.NewTabItem("Login", scroll(e.authForm())),
		container.NewTabItem("Login Stages", e.stages.content()),
		container.NewTabItem("Browser", scroll(e.browserForm())),
		container.NewTabItem("Timing & Logging", scroll(e.timingForm())),
		container.NewTabItem("Destinations", e.destinationsPane()),
	)
	tabs.SetTabLocation(container.TabLocationTop)

	launch := widget.NewButton("Launch", func() { e.launch() })
	save := widget.NewButton("Save", func() { e.save() })
	save.Importance = widget.HighImportance
	closeBtn := widget.NewButton("Close", e.requestClose)
	footer := container.NewVBox(e.status, container.NewHBox(layout.NewSpacer(), closeBtn, launch, save))

	return container.NewBorder(header, footer, nil, nil, tabs)
}

// rows builds the rows of root-level settings.
func (e *configEditor) rows(settings ...settingRow) []fyne.CanvasObject {
	objects := make([]fyne.CanvasObject, 0, len(settings))
	for _, setting := range settings {
		objects = append(objects, e.settingRowObject(setting))
	}
	return objects
}

// stagesChanged shows the simple login settings only while they are in use.
func (e *configEditor) stagesChanged() {
	active := len(e.stages.stages) > 0
	e.enabled["auth_stages"] = active
	if active {
		e.simpleLogin.Hide()
		e.stagesNote.Show()
	} else {
		e.simpleLogin.Show()
		e.stagesNote.Hide()
	}
}

func (e *configEditor) authForm() fyne.CanvasObject {
	e.stagesNote = widget.NewLabel("The login pages are described in the Login Stages tab. The simple username, password and TOTP selectors are hidden, because they are not used.")
	e.stagesNote.Wrapping = fyne.TextWrapWord
	e.simpleLogin = formSection("Simple login", "For username, password and an optional TOTP code, in this order. For anything else, use the Login Stages tab.", e.rows(
		settingRow{"username_selector", "Username selector", "CSS or XPath selector for the username input.", e.usernameSelector},
		settingRow{"password_selector", "Password selector", "CSS or XPath selector for the password input.", e.passwordSelector},
		settingRow{"submit_selector", "Submit selector", "CSS or XPath selector for the main submit button.", e.submitSelector},
		settingRow{"totp_selector", "TOTP selector", "CSS or XPath selector for the TOTP/MFA code input.", e.totpSelector},
		settingRow{"totp_step", "TOTP is asked for", "Whether the code is on the same page as the password (totp_step 1) or on the next one (totp_step 2).", e.totpStep},
		settingRow{"totp_submit_selector", "TOTP submit selector", "Optional button selector used after the code when it is asked for on the next page. Falls back to the submit selector.", e.totpSubmitSelector},
	)...)
	return container.NewVBox(
		formSection("Addresses", "", e.rows(
			settingRow{"auth_start_url", "Auth start URL", "URL where the login flow begins.", e.authStartURL},
			settingRow{"auth_done_url", "Auth done URL", "URL substring that marks authentication as complete in full-auto mode.", e.authDoneURL},
			settingRow{"navigate_url", "Navigate URL", "Target URL to open after authentication succeeds.", e.navigateURL},
			settingRow{"done_selector", "Done selector", "Optional selector whose appearance marks login success.", e.doneSelector},
		)...),
		formSection("Credentials", "", e.rows(
			settingRow{"username_value", "Username", "Username or email to type into the username field. Can also come from the environment variable WEBATOR_USERNAME.", e.usernameValue},
			settingRow{"password_value", "Password", "Password to type. This is saved into the JSON file. To keep it out, use the environment variable WEBATOR_PASSWORD or --password-stdin.", e.passwordValue},
			settingRow{"totp_secret", "TOTP secret", "Base32 TOTP secret used to generate MFA codes. This is saved into the JSON file. To keep it out, use the environment variable WEBATOR_TOTP_SECRET.", e.totpSecret},
		)...),
		e.stagesNote,
		e.simpleLogin,
	)
}

func (e *configEditor) browserForm() fyne.CanvasObject {
	return container.NewVBox(
		formSection("Window", "", e.rows(
			settingRow{"headless", "Headless", "Run Chrome without a visible browser window.", e.headless},
			settingRow{"app_mode", "App mode", "Open Chrome with --app=URL, hiding the address bar and tabs.", e.appMode},
			settingRow{"kiosk", "Kiosk", "Run the browser fullscreen/kiosk-style.", e.kiosk},
			settingRow{"start_maximized", "Start maximized", "Maximize the browser window after launch, including app mode.", e.startMaximized},
			settingRow{"incognito", "Incognito", "Launch Chrome/Edge in a private session.", e.incognito},
			settingRow{"viewport_width", "Viewport width", "Headless viewport width in pixels.", e.viewportWidth},
			settingRow{"viewport_height", "Viewport height", "Headless viewport height in pixels.", e.viewportHeight},
		)...),
		formSection("Buttons shown in the page", "", e.rows(
			settingRow{"kiosk_close_button", "Close button", "Show the injected Close button. When not explicitly set, it is enabled only in kiosk mode.", e.kioskCloseButton},
			settingRow{"kiosk_close_button_label", "Close button label", "Text shown on the injected Close button.", e.kioskCloseButtonLabel},
			settingRow{"kiosk_close_button_position", "Close button position", "Corner for the injected Close button.", e.kioskCloseButtonPosition},
			settingRow{"kiosk_close_button_swap_position", "Close button can be moved", "Allow a right-click or press-and-hold to move the Close button across the screen.", e.kioskCloseButtonSwapPosition},
			settingRow{"browser_controls", "Browser controls", "Show injected Back, Forward, and Refresh controls. Useful in kiosk or app mode.", e.browserControls},
			settingRow{"browser_controls_position", "Controls position", "Corner for the injected browser controls.", e.browserControlsPosition},
			settingRow{"browser_controls_swap_position", "Controls can be moved", "Allow a right-click or press-and-hold to move the controls across the screen.", e.browserControlsSwapPosition},
		)...),
		formSection("Permissions", "", e.rows(
			settingRow{"disable_context_menu", "Context menu", "When off, right-click context menus are blocked.", e.disableContextMenu},
			settingRow{"disable_dev_tools", "Developer tools", "When off, developer tools are blocked.", e.disableDevTools},
			settingRow{"disable_translate", "Translate prompts", "When on, browser translation prompts are allowed.", e.disableTranslate},
			settingRow{"disable_pinch", "Pinch zoom", "When on, pinch/zoom gestures are allowed.", e.disablePinch},
			settingRow{"disable_touch_adjustment", "Touch adjustment UI", "When on, browser touch adjustment UI is allowed.", e.disableTouchAdjustment},
			settingRow{"kiosk_printing", "Kiosk printing", "Enable kiosk-friendly printing behavior.", e.kioskPrinting},
			settingRow{"overscroll_history_navigation", "Swipe to go back", "Going back or forward by swiping: 0 = off, 1 = on, 2 = touchscreen only.", e.overscrollHistoryNavigation},
			settingRow{"pull_to_refresh", "Pull to refresh", "0 = off, 1 = on, 2 = touchscreen only.", e.pullToRefresh},
		)...),
		formSection("Network", "", e.rows(
			settingRow{"proxy", "Proxy", "HTTP/HTTPS proxy URL, for example http://proxy:8080.", e.proxy},
			settingRow{"ignore_cert_errors", "Certificate errors", "Launch Chrome with certificate errors ignored. Use only for trusted internal/dev sites.", e.ignoreCertErrors},
			settingRow{"user_agent", "User agent", "Browser User-Agent string. Leave empty to use the browser's own.", e.userAgent},
		)...),
		formSection("Advanced", "", e.rows(
			settingRow{"browser_path", "Browser path", "Explicit path to Chrome or Edge. Leave empty for auto-detect.", e.browserPath},
			settingRow{"edge_kiosk_type", "Edge kiosk type", "Microsoft Edge kiosk type used when kiosk is enabled.", e.edgeKioskType},
			settingRow{"disable_features", "Disable features", "Comma-separated Chrome features to disable in addition to webator defaults.", e.disableFeatures},
			settingRow{"no_first_run", "First-run checks", "When on, Chrome/Edge first-run checks are allowed.", e.noFirstRun},
			settingRow{"no_default_browser_check", "Default browser check", "When on, default-browser checks and prompts are allowed.", e.noDefaultBrowserCheck},
			settingRow{"webview", "Embedded webview", "Use the native embedded webview instead of launching Chrome or Edge. Does not support login stages or destinations.", e.webview},
			settingRow{"webview_title", "Webview title", "Optional title for the embedded webview window.", e.webviewTitle},
		)...),
	)
}

// waitOverrideNames are the steps of the simple login with their own timeout.
var waitOverrideNames = []string{"username", "password", "totp"}

func (e *configEditor) timingForm() fyne.CanvasObject {
	var waits []fyne.CanvasObject
	for i, label := range []string{"Username field (ms)", "Password field (ms)", "TOTP field (ms)"} {
		waits = append(waits, formRow(e.window, label, "How long to wait for this field of the simple login. Leave empty to use the general timeout. Login stages have their own timeout.", e.waitFields[waitOverrideNames[i]]))
	}
	return container.NewVBox(
		formSection("Login", "", e.rows(
			settingRow{"timeout", "Timeout (seconds)", "Limit for one login attempt, 0 for no limit.", e.timeout},
			settingRow{"retry_count", "Retries", "How often a failed login attempt is repeated. Webator does not repeat a login that timed out after the password was submitted, so that accounts are not locked.", e.retryCount},
			settingRow{"retry_delay_ms", "Retry delay (ms)", "Delay between retry attempts in milliseconds.", e.retryDelayMs},
			settingRow{"wait_after_submit_ms", "Wait after submit (ms)", "Extra delay after clicking submit, useful for slow multi-step login pages.", e.waitAfterSubmitMs},
			settingRow{"poll_interval_ms", "Poll interval (ms)", "How often webator checks for elements while waiting.", e.pollInterval},
		)...),
		formSection("Waiting for single fields", "", waits...),
		formSection("Logging", "", e.rows(
			settingRow{"log_level", "Log level", "Minimum log level written to the log output.", e.logLevel},
			settingRow{"log_file", "Log file", "Path to the JSON log file. Leave empty for the default temp log file.", e.logFile},
		)...),
	)
}

func (e *configEditor) initDestinationLists() {
	e.destList = widget.NewList(
		func() int { return len(e.destinations) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			obj.(*widget.Label).SetText(destinationDisplayName(e.destinations[id], id))
		},
	)
	e.destList.OnSelected = func(id widget.ListItemID) {
		e.selectedDest = id
		e.selectedURL = -1
		e.urlList.Refresh()
	}

	e.urlList = widget.NewList(
		func() int {
			if e.selectedDest < 0 || e.selectedDest >= len(e.destinations) {
				return 0
			}
			return len(e.destinations[e.selectedDest].URLs)
		},
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			obj.(*widget.Label).SetText(urlDisplayName(e.destinations[e.selectedDest].URLs[id], id))
		},
	)
	e.urlList.OnSelected = func(id widget.ListItemID) {
		e.selectedURL = id
	}

	if len(e.destinations) > 0 {
		e.destList.Select(0)
	}
}

func (e *configEditor) destinationsPane() fyne.CanvasObject {
	addDest := widget.NewButton("Add Destination", func() {
		e.destinations = append(e.destinations, Destination{Name: "New Destination"})
		e.enabled["destinations"] = true
		e.selectedDest = len(e.destinations) - 1
		e.selectedURL = -1
		e.destList.Refresh()
		e.destList.Select(e.selectedDest)
		e.openDestinationEditor(e.selectedDest)
	})
	removeDest := widget.NewButton("Remove Destination", func() {
		if e.selectedDest < 0 || e.selectedDest >= len(e.destinations) {
			return
		}
		idx := e.selectedDest
		e.destinations = append(e.destinations[:idx], e.destinations[idx+1:]...)
		if len(e.destinations) > 0 {
			if idx >= len(e.destinations) {
				idx = len(e.destinations) - 1
			}
			e.selectedDest = idx
			e.selectedURL = -1
		} else {
			e.selectedDest = -1
			e.selectedURL = -1
		}
		e.destList.Refresh()
		e.urlList.Refresh()
		if e.selectedDest >= 0 {
			e.destList.Select(idx)
		}
	})
	editDest := widget.NewButton("Edit Destination", func() {
		if e.selectedDest >= 0 && e.selectedDest < len(e.destinations) {
			e.openDestinationEditor(e.selectedDest)
		}
	})

	addURL := widget.NewButton("Add URL", func() {
		if e.selectedDest < 0 || e.selectedDest >= len(e.destinations) {
			e.setStatus("Select a destination first", true)
			return
		}
		e.destinations[e.selectedDest].URLs = append(e.destinations[e.selectedDest].URLs, DestinationURL{Label: "New URL"})
		e.urlList.Refresh()
		e.urlList.Select(len(e.destinations[e.selectedDest].URLs) - 1)
		e.openURLEditor(e.selectedDest, len(e.destinations[e.selectedDest].URLs)-1)
	})
	removeURL := widget.NewButton("Remove URL", func() {
		if e.selectedDest < 0 || e.selectedDest >= len(e.destinations) {
			return
		}
		urls := e.destinations[e.selectedDest].URLs
		if e.selectedURL < 0 || e.selectedURL >= len(urls) {
			return
		}
		idx := e.selectedURL
		e.destinations[e.selectedDest].URLs = append(urls[:idx], urls[idx+1:]...)
		if len(e.destinations[e.selectedDest].URLs) > 0 {
			if idx >= len(e.destinations[e.selectedDest].URLs) {
				idx = len(e.destinations[e.selectedDest].URLs) - 1
			}
			e.selectedURL = idx
		} else {
			e.selectedURL = -1
		}
		e.urlList.Refresh()
		if e.selectedURL >= 0 {
			e.urlList.Select(idx)
		}
	})
	editURL := widget.NewButton("Edit URL", func() {
		if e.selectedDest >= 0 && e.selectedDest < len(e.destinations) && e.selectedURL >= 0 && e.selectedURL < len(e.destinations[e.selectedDest].URLs) {
			e.openURLEditor(e.selectedDest, e.selectedURL)
		}
	})

	left := container.NewBorder(
		container.NewVBox(widget.NewLabelWithStyle("Destinations", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), container.NewGridWithColumns(2, addDest, removeDest)),
		editDest,
		nil,
		nil,
		e.destList,
	)
	right := container.NewBorder(
		container.NewVBox(widget.NewLabelWithStyle("URLs", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), container.NewGridWithColumns(2, addURL, removeURL)),
		editURL,
		nil,
		nil,
		e.urlList,
	)
	split := container.NewVSplit(left, right)
	split.SetOffset(0.5)
	return split
}

func (e *configEditor) openDestinationEditor(index int) {
	if index < 0 || index >= len(e.destinations) {
		return
	}
	e.openScopedEditor("Destination settings", scopedJSON(e.destinations[index], "urls"), scopedSections(false), func(raw map[string]json.RawMessage) error {
		previous := e.destinations[index]
		urls := e.destinations[index].URLs
		data, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		var updated Destination
		if err := json.Unmarshal(data, &updated); err != nil {
			return err
		}
		updated.URLs = urls
		e.destinations[index] = updated
		if err := validateDestinationTags(e.destinations); err != nil {
			e.destinations[index] = previous
			return err
		}
		e.destList.Refresh()
		e.urlList.Refresh()
		return nil
	})
}

func (e *configEditor) openURLEditor(destinationIndex, urlIndex int) {
	if destinationIndex < 0 || destinationIndex >= len(e.destinations) || urlIndex < 0 || urlIndex >= len(e.destinations[destinationIndex].URLs) {
		return
	}
	e.openScopedEditor("URL settings", scopedJSON(e.destinations[destinationIndex].URLs[urlIndex]), scopedSections(true), func(raw map[string]json.RawMessage) error {
		previous := e.destinations[destinationIndex].URLs[urlIndex]
		data, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		var updated DestinationURL
		if err := json.Unmarshal(data, &updated); err != nil {
			return err
		}
		e.destinations[destinationIndex].URLs[urlIndex] = updated
		if err := validateDestinationTags(e.destinations); err != nil {
			e.destinations[destinationIndex].URLs[urlIndex] = previous
			return err
		}
		e.urlList.Refresh()
		return nil
	})
}

// rawString renders a JSON text or number for an entry field.
func rawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value interface{}
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return fmt.Sprint(value)
}
func mustInt(value string) int { parsed, _ := strconv.Atoi(value); return parsed }

func scopedJSON(value interface{}, skip ...string) map[string]json.RawMessage {
	data, _ := json.Marshal(value)
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(data, &raw)
	skipSet := map[string]bool{}
	for _, key := range skip {
		skipSet[key] = true
	}
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		key := strings.Split(field.Tag.Get("json"), ",")[0]
		if key == "" || skipSet[key] {
			delete(raw, key)
			continue
		}
		if v.Field(i).IsZero() {
			delete(raw, key)
		}
	}
	return raw
}

func (e *configEditor) save() {
	if err := e.writeConfig(); err != nil {
		e.setStatus(err.Error(), true)
		return
	}
	e.markSaved()
	e.removeLaunchConfig()
	e.setStatus("Saved "+e.path, false)
}

func (e *configEditor) markSaved() {
	state, err := e.currentState()
	if err == nil {
		e.savedState = state
	}
}

func (e *configEditor) currentState() ([]byte, error) {
	cfg, err := e.config()
	if err != nil {
		return nil, err
	}
	return e.marshalEnabledConfig(cfg)
}

func (e *configEditor) requestClose() {
	state, err := e.currentState()
	if err == nil && string(state) == string(e.savedState) {
		e.app.Quit()
		return
	}
	dialog.ShowConfirm(
		"Discard unsaved changes?",
		"The selected config file has not been updated. Close without saving your editor changes?",
		func(ok bool) {
			if ok {
				e.app.Quit()
			}
		},
		e.window,
	)
}

func (e *configEditor) writeConfig() error {
	return e.writeConfigTo(e.path)
}

func (e *configEditor) writeConfigTo(path string) error {
	cfg, err := e.config()
	if err != nil {
		return err
	}

	data, err := e.marshalEnabledConfig(cfg)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return nil
}

func (e *configEditor) launch() {
	authStartURL := widget.NewEntry()
	authStartURL.SetText(e.launchAuthStartURL)
	username := widget.NewEntry()
	username.SetText(e.launchUsername)
	password := widget.NewPasswordEntry()
	password.SetText(e.launchPassword)
	totpSecret := widget.NewPasswordEntry()
	totpSecret.SetText(e.launchTOTPSecret)
	destinationTags := widget.NewEntry()
	destinationTags.SetText(e.launchDestinationTags)
	debug := widget.NewCheck("Enable debug logging", nil)
	debug.SetChecked(e.launchDebug)
	headless := widget.NewSelect([]string{triAuto, triEnabled, triDisabled}, nil)
	headless.SetSelected(e.launchHeadless)
	if headless.Selected == "" {
		headless.SetSelected(triAuto)
	}

	extra := widget.NewEntry()
	extra.SetText(e.launchExtra)
	extra.SetPlaceHolder("Optional, for example: --debug --headless=false")
	form := widget.NewForm(
		widget.NewFormItem("Auth start URL", authStartURL),
		widget.NewFormItem("Username", username),
		widget.NewFormItem("Password", password),
		widget.NewFormItem("TOTP secret", totpSecret),
		widget.NewFormItem("Destination tags", destinationTags),
		widget.NewFormItem("Headless", headless),
		widget.NewFormItem("Debug", debug),
		widget.NewFormItem("Additional arguments", extra),
	)
	content := container.NewScroll(form)
	content.SetMinSize(fyne.NewSize(620, 380))
	dialog.NewCustomConfirm("Launch webator", "Launch", "Cancel", content, func(ok bool) {
		if !ok {
			return
		}
		e.launchAuthStartURL = authStartURL.Text
		e.launchUsername = username.Text
		e.launchPassword = password.Text
		e.launchTOTPSecret = totpSecret.Text
		e.launchDestinationTags = destinationTags.Text
		e.launchHeadless = headless.Selected
		e.launchDebug = debug.Checked
		e.launchExtra = extra.Text
		if err := e.writeLaunchConfig(); err != nil {
			e.setStatus(err.Error(), true)
			return
		}
		args, err := splitCLIArgs(extra.Text)
		if err != nil {
			e.setStatus(err.Error(), true)
			return
		}
		args = append(buildLaunchArgs(launchOptions{
			AuthStartURL:    authStartURL.Text,
			Username:        username.Text,
			DestinationTags: destinationTags.Text,
			Headless:        headless.Selected,
			Debug:           debug.Checked,
		}), args...)
		executable, err := os.Executable()
		if err != nil {
			e.setStatus(err.Error(), true)
			return
		}
		config, err := e.currentState()
		if err != nil {
			e.setStatus(err.Error(), true)
			return
		}
		cmd := launchCommand(executable, config, args, launchSecrets(password.Text, totpSecret.Text))
		if err := cmd.Start(); err != nil {
			e.setStatus(fmt.Sprintf("launch failed: %v", err), true)
			return
		}
		go func() { _ = cmd.Wait() }()
		e.setStatus("Launched using the current unsaved editor state", false)
	}, e.window).Show()
}

// writeLaunchConfig saves the editor state next to the config, which stays
// untouched until Save is used.
// The private snapshot allows to continue after a crash. It may contain secrets
// and is deleted when the editor saves or closes.
func (e *configEditor) writeLaunchConfig() error {
	if e.launchConfigPath == "" {
		file, err := os.CreateTemp(filepath.Dir(e.path), "."+filepath.Base(e.path)+".webator-launch-*.json")
		if err != nil {
			return fmt.Errorf("create launch config: %w", err)
		}
		e.launchConfigPath = file.Name()
		if err := file.Close(); err != nil {
			return fmt.Errorf("close launch config: %w", err)
		}
	}
	return e.writeConfigTo(e.launchConfigPath)
}

func (e *configEditor) removeLaunchConfig() {
	if e.launchConfigPath == "" {
		return
	}
	_ = os.Remove(e.launchConfigPath)
	e.launchConfigPath = ""
}

// launchCommand hands the config to the child through standard input, and
// secrets through the environment. Arguments are visible to other users.
func launchCommand(executable string, config []byte, args, secrets []string) *exec.Cmd {
	cmd := exec.Command(executable, append([]string{"--config", "-"}, args...)...)
	cmd.Stdin = bytes.NewReader(config)
	cmd.Env = append(os.Environ(), secrets...)
	return cmd
}

type launchOptions struct {
	AuthStartURL, Username, DestinationTags, Headless string
	Debug                                             bool
}

func launchSecrets(password, totpSecret string) []string {
	var variables []string
	if password != "" {
		variables = append(variables, "WEBATOR_PASSWORD="+password)
	}
	if totpSecret != "" {
		variables = append(variables, "WEBATOR_TOTP_SECRET="+totpSecret)
	}
	return variables
}

func buildLaunchArgs(options launchOptions) []string {
	args := make([]string, 0, 13)
	appendValue := func(flag, value string) {
		if strings.TrimSpace(value) != "" {
			args = append(args, flag, value)
		}
	}
	appendValue("--auth-start-url", options.AuthStartURL)
	appendValue("--username-value", options.Username)
	appendValue("--destination-tags", options.DestinationTags)
	if options.Headless == triEnabled {
		args = append(args, "--headless=true")
	} else if options.Headless == triDisabled {
		args = append(args, "--headless=false")
	}
	if options.Debug {
		args = append(args, "--debug")
	}
	return args
}

// splitCLIArgs accepts quoted values without invoking a shell.
func splitCLIArgs(input string) ([]string, error) {
	var args []string
	var current strings.Builder
	var quote rune
	escaped := false
	flush := func() {
		if current.Len() > 0 {
			args = append(args, current.String())
			current.Reset()
		}
	}
	for _, char := range input {
		if escaped {
			current.WriteRune(char)
			escaped = false
			continue
		}
		if char == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if char == quote {
				quote = 0
			} else {
				current.WriteRune(char)
			}
			continue
		}
		switch char {
		case '\'', '"':
			quote = char
		case ' ', '\t', '\n':
			flush()
		default:
			current.WriteRune(char)
		}
	}
	if escaped {
		return nil, errors.New("additional arguments end with an unfinished escape")
	}
	if quote != 0 {
		return nil, errors.New("additional arguments contain an unclosed quote")
	}
	flush()
	return args, nil
}

func (e *configEditor) marshalEnabledConfig(cfg Config) ([]byte, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	for key := range raw {
		if key != "destinations" && !e.enabled[key] {
			delete(raw, key)
		}
	}
	if len(e.destinations) == 0 && !e.enabled["destinations"] {
		delete(raw, "destinations")
	} else if len(e.destinations) > 0 {
		destinations := make([]map[string]json.RawMessage, 0, len(e.destinations))
		for _, destination := range e.destinations {
			destinationRaw := scopedJSON(destination, "urls")
			if len(destination.URLs) > 0 {
				urls := make([]map[string]json.RawMessage, 0, len(destination.URLs))
				for _, target := range destination.URLs {
					urls = append(urls, scopedJSON(target))
				}
				urlsRaw, err := json.Marshal(urls)
				if err != nil {
					return nil, err
				}
				destinationRaw["urls"] = urlsRaw
			}
			destinations = append(destinations, destinationRaw)
		}
		destinationsRaw, err := json.Marshal(destinations)
		if err != nil {
			return nil, err
		}
		raw["destinations"] = destinationsRaw
	}
	return json.MarshalIndent(raw, "", "  ")
}

func (e *configEditor) config() (Config, error) {
	parseInt := func(name, value string) (int, error) {
		if value == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(value)
		if err != nil {
			return 0, fmt.Errorf("%s must be an integer", name)
		}
		return n, nil
	}

	overscrollHistoryNavigation, err := parseInt("overscroll_history_navigation", e.overscrollHistoryNavigation.Text)
	if err != nil {
		return Config{}, err
	}
	pullToRefresh, err := parseInt("pull_to_refresh", e.pullToRefresh.Text)
	if err != nil {
		return Config{}, err
	}
	viewportWidth, err := parseInt("viewport_width", e.viewportWidth.Text)
	if err != nil {
		return Config{}, err
	}
	viewportHeight, err := parseInt("viewport_height", e.viewportHeight.Text)
	if err != nil {
		return Config{}, err
	}
	waitAfterSubmitMs, err := parseInt("wait_after_submit_ms", e.waitAfterSubmitMs.Text)
	if err != nil {
		return Config{}, err
	}
	timeout, err := parseInt("timeout", e.timeout.Text)
	if err != nil {
		return Config{}, err
	}
	retryCount, err := parseInt("retry_count", e.retryCount.Text)
	if err != nil {
		return Config{}, err
	}
	retryDelayMs, err := parseInt("retry_delay_ms", e.retryDelayMs.Text)
	if err != nil {
		return Config{}, err
	}
	pollIntervalMs, err := parseInt("poll_interval_ms", e.pollInterval.Text)
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		AuthStartURL:                 e.authStartURL.Text,
		AuthDoneURL:                  e.authDoneURL.Text,
		NavigateURL:                  e.navigateURL.Text,
		UsernameSelector:             e.usernameSelector.Text,
		UsernameValue:                e.usernameValue.Text,
		PasswordSelector:             e.passwordSelector.Text,
		PasswordValue:                e.passwordValue.Text,
		TOTPSecret:                   e.totpSecret.Text,
		TOTPSelector:                 e.totpSelector.Text,
		TOTPSubmitSelector:           e.totpSubmitSelector.Text,
		SubmitSelector:               e.submitSelector.Text,
		DoneSelector:                 e.doneSelector.Text,
		Headless:                     e.headless.Checked,
		AppMode:                      e.appMode.Checked,
		Kiosk:                        e.kiosk.Checked,
		KioskCloseButton:             triStateToBoolPtr(e.kioskCloseButton.Selected),
		KioskCloseButtonLabel:        e.kioskCloseButtonLabel.Text,
		KioskCloseButtonPosition:     e.kioskCloseButtonPosition.Selected,
		KioskCloseButtonSwapPosition: e.kioskCloseButtonSwapPosition.Checked,
		BrowserControls:              e.browserControls.Checked,
		BrowserControlsPosition:      e.browserControlsPosition.Selected,
		BrowserControlsSwapPosition:  e.browserControlsSwapPosition.Checked,
		StartMaximized:               e.startMaximized.Checked,
		Webview:                      e.webview.Checked,
		WebviewTitle:                 e.webviewTitle.Text,
		Incognito:                    e.incognito.Checked,
		BrowserPath:                  e.browserPath.Text,
		UserAgent:                    e.userAgent.Text,
		Proxy:                        e.proxy.Text,
		IgnoreCertErrors:             e.ignoreCertErrors.Checked,
		DisableContextMenu:           !e.disableContextMenu.Checked,
		DisableDevTools:              !e.disableDevTools.Checked,
		DisableTranslate:             !e.disableTranslate.Checked,
		DisablePinch:                 !e.disablePinch.Checked,
		DisableTouchAdjustment:       !e.disableTouchAdjustment.Checked,
		KioskPrinting:                e.kioskPrinting.Checked,
		DisableFeatures:              e.disableFeatures.Text,
		EdgeKioskType:                e.edgeKioskType.Text,
		NoFirstRun:                   !e.noFirstRun.Checked,
		NoDefaultBrowserCheck:        !e.noDefaultBrowserCheck.Checked,
		OverscrollHistoryNavigation:  overscrollHistoryNavigation,
		PullToRefresh:                pullToRefresh,
		ViewportWidth:                viewportWidth,
		ViewportHeight:               viewportHeight,
		TOTPStep:                     totpStepValue(e.totpStep.Selected),
		WaitAfterSubmitMs:            waitAfterSubmitMs,
		Timeout:                      timeout,
		RetryCount:                   retryCount,
		RetryDelayMs:                 retryDelayMs,
		PollIntervalMs:               pollIntervalMs,
		LogLevel:                     e.logLevel.Selected,
		LogFile:                      e.logFile.Text,
	}
	cfg.AuthStages = append([]AuthStage{}, e.stages.stages...)
	cfg.Destinations = append([]Destination(nil), e.destinations...)
	cfg.WaitOverrides = map[string]WaitOverride{}
	for name, override := range e.waitOverrides {
		cfg.WaitOverrides[name] = override
	}
	for _, name := range waitOverrideNames {
		timeout, err := parseOptionalInt(name+" field timeout", e.waitFields[name].Text)
		if err != nil {
			return Config{}, err
		}
		if delete(cfg.WaitOverrides, name); timeout > 0 {
			cfg.WaitOverrides[name] = WaitOverride{TimeoutMs: timeout}
		}
	}
	e.enabled["wait_overrides"] = len(cfg.WaitOverrides) > 0
	normalizeConfig(&cfg)
	return cfg, nil
}

func (e *configEditor) setStatus(text string, isError bool) {
	showStatus(e.status, text, isError)
}

func entry(value string) *widget.Entry {
	e := widget.NewEntry()
	e.SetText(value)
	return e
}

func passwordEntry(value string) *widget.Entry {
	e := widget.NewPasswordEntry()
	e.SetText(value)
	return e
}

func check(label string, value bool) *widget.Check {
	c := widget.NewCheck(label, nil)
	c.SetChecked(value)
	return c
}

func positionSelect(value, fallback string) *widget.Select {
	selectField := widget.NewSelect([]string{"top-left", "top-right", "bottom-left", "bottom-right"}, nil)
	selectField.SetSelected(controlPosition(value, fallback))
	return selectField
}

func scroll(content fyne.CanvasObject) fyne.CanvasObject {
	s := container.NewScroll(content)
	s.SetMinSize(fyne.NewSize(820, 560))
	return s
}

func boolPtrToTriState(value *bool) string {
	if value == nil {
		return triAuto
	}
	if *value {
		return triEnabled
	}
	return triDisabled
}

func triStateToBoolPtr(value string) *bool {
	switch value {
	case triEnabled:
		v := true
		return &v
	case triDisabled:
		v := false
		return &v
	default:
		return nil
	}
}

func destinationDisplayName(dest Destination, index int) string {
	if dest.Name != "" {
		return dest.Name
	}
	if dest.Tag != "" {
		return dest.Tag
	}
	return fmt.Sprintf("Destination %d", index+1)
}

func urlDisplayName(url DestinationURL, index int) string {
	if url.Label != "" {
		return url.Label
	}
	if url.AuthStartURL != "" {
		return url.AuthStartURL
	}
	if url.NavigateURL != "" {
		return url.NavigateURL
	}
	return fmt.Sprintf("URL %d", index+1)
}
