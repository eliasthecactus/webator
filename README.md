<p align="center">
  <img src="icon.png" width="110" alt="webator" />
</p>

<h1 align="center">webator</h1>

<p align="center">Enterprise-grade browser automation — SSO, MFA, and post-login navigation, driven by a real Chrome window.</p>

---
It drives a real Chrome or Edge browser (via [chromedp](https://github.com/chromedp/chromedp))
to automate web-based authentication flows — including multi-step SSO logins,
TOTP/MFA challenges, and post-login navigation.

---

## Download

Pre-built binaries are available on the [Releases](../../releases) page. Linux (ARM64) is included from version 1.6.0 on.

| Platform | File |
|----------|------|
| macOS (Apple Silicon) | `webator-darwin-arm64` |
| macOS (Intel) | `webator-darwin-amd64` |
| Linux (x86-64) | `webator-linux-amd64` |
| Linux (ARM64) | `webator-linux-arm64` |
| Windows (x86-64) | `webator-windows-amd64.exe` |

```bash
# macOS example
curl -L https://github.com/eliasthecactus/webator/releases/latest/download/webator-darwin-arm64 \
  -o webator && chmod +x webator
```

---

## Build from Source

```bash
git clone https://github.com/eliasthecactus/webator
cd webator
go mod tidy
go build -o webator .
```

Requires Go 1.26 or newer.

---
## VirusTotal uploads

The release workflow does upload built binaries to VirusTotal automatically when a `VIRUSTOTAL_API_KEY` repository secret is configured.


---
## Overview

webator supports two operating modes:

| Mode | When | Description |
|------|------|-------------|
| **Manual** | `--auth-done-url` / `--navigate-url` not set | Fills credentials and keeps the browser open for you to take over. |
| **Full-Auto** | Both `--auth-done-url` and `--navigate-url` set | Fills credentials, waits for the auth-done URL, navigates to the target, and keeps the browser open until Ctrl+C. |

### Browser visibility vs. logging

These two things are independent:

| Flag | Controls |
|------|----------|
| `--headless` | Whether a browser window is shown. Default: **off** (window is always visible unless you pass `--headless`). |
| `--debug` | Whether logs go to stdout (human-readable) or to the log file (JSON). Does **not** affect the browser window. |

---

## Quick Start

### Manual Mode

```bash
./webator \
  --auth-start-url "https://auth.immoscout24.ch/u/login" \
  --username-selector "#username" \
  --username-value "mail@eliasthecactus.ch" \
  --password-selector "#password" \
  --password-value "s3cret" \
  --submit-selector "//html/body/div/main/div/div/div[1]/main/section/div/div/div/form/div[2]/button"
```

### Full-Auto Mode

```bash
./webator \
  --auth-start-url   "https://auth.immoscout24.ch/u/login" \
  --auth-done-url    "https://www.immoscout24.ch/de/account-overview" \
  --navigate-url     "https://www.immoscout24.ch/de/immobilienbewertung/my-realestate" \
  --username-selector "#email" \
  --username-value   "mail@eliasthecactus.ch" \
  --password-selector "#password" \
  --password-value   "s3cret" \
  --submit-selector "//html/body/div/main/div/div/div[1]/main/section/div/div/div/form/div[2]/button"
```

The browser stays open after navigation. Press **Ctrl+C** or close the browser to exit.

### Headless / Script Mode

```bash
./webator --headless --config ./my-login.json
```

No window is shown. Logs go to `$TMPDIR/browser-automation.log`.

### Webview Mode

```bash
./webator --webview --debug --auth-start-url "https://login.example.com" --webview-title "Login"
```

This opens the auth page in an embedded native webview window instead of launching an external browser. The embedded window title can be set explicitly with `--webview-title` or `webview_title` in config. If not provided, the title is derived from `navigate-url` when present, otherwise from `auth-start-url`.

In `--debug` mode, a GUI window is shown with a log box. Full-auto authentication is not supported in this mode; the user must complete login manually.

### Kiosk Mode

```bash
./webator --kiosk --incognito --auth-start-url "https://login.example.com" --browser-path "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"
```

This enables kiosk-friendly browser options such as fullscreen mode, disabled context menu, disabled dev tools and translation, and touchscreen/pinch restrictions.

When kiosk mode is enabled, webator injects a small close button into the browser page by default. Clicking it closes the browser and exits webator. The button is injected on new pages and kept present during SPA updates.


### Debug Mode (verbose stdout logs)

```bash
./webator --debug --config ./my-login.json
```

Logs are printed to stdout in human-readable format. The browser window follows the `--headless` flag as normal.

---

## Using a Config File

All flags can be set in a JSON config file. CLI flags override the file, except for settings
of a [destination](#field-precedence).

```bash
./webator --config ./my-login.json
./webator --config ./my-login.json --check-config   # only check it, without a browser
generate-config | ./webator --config -              # read it from standard input
```

A blank template is included at [`config.json`](./config.json). Config keys use **snake_case**.
Unknown keys are rejected. For notes, use keys that are named `comment` or start with
`comment_` (the config editor removes them when it saves).

### Keeping secrets out of files and arguments

Arguments are visible to other users in the process list. Use environment variables or
standard input instead:

```bash
WEBATOR_USERNAME=alice WEBATOR_PASSWORD=... WEBATOR_TOTP_SECRET=... ./webator --config ./my-login.json
get-password | ./webator --config ./my-login.json --password-stdin
```

They replace the values at the top level of the config file. A flag such as `--username-value`
wins over its environment variable.

### Changing any setting with `--set`

`--set key=value` sets any config key, including those without their own flag, and wins over
everything else, including destinations. It can be repeated. Lists and objects are written as JSON.

```bash
./webator --config multi-config.json --set username_value=alice --set timeout=90
```

### Config editor

```bash
./webator --edit-config ./my-login.json
```

- Only settings you change are written to the file. The arrow next to a field restores the default.
- **Test** next to a selector opens the login page in a separate browser window and tells you whether the selector matches. For a field on a later page, log in by hand in that window and test again.
- **Launch** starts webator with the current state, without saving it. A hidden copy next to the config file allows you to continue after a crash. It is deleted when you save or close the editor.

The embedded webview title can be configured with `webview_title` in JSON. If omitted, webview mode will derive a title from `navigate_url` first, then `auth_start_url`.

### Example config — simple login (not tested by me)

```json
{
  "auth_start_url": "https://login.example.com",
  "auth_done_url":  "https://app.example.com/home",
  "navigate_url":   "https://app.example.com/reports",
  "username_selector": "#email",
  "username_value":    "alice@example.com",
  "password_selector": "#password",
  "password_value":    "hunter2",
  "submit_selector":   "button[type='submit']",
  "timeout": 90,
  "retry_count": 3
}
```

### Example config — TOTP / MFA (not tested by me)

```json
{
  "auth_start_url":  "https://login.example.com",
  "auth_done_url":   "https://app.example.com/",
  "navigate_url":    "https://app.example.com/data",
  "username_selector": "#username",
  "username_value":    "alice@example.com",
  "password_selector": "#password",
  "password_value":    "s3cret",
  "submit_selector":   "#loginBtn",
  "totp_secret":    "JBSWY3DPEHPK3PXP",
  "totp_selector":  "#mfa-code",
  "totp_submit_selector": "#verifyBtn",
  "totp_step":      2,
  "wait_after_submit_ms": 1000
}
```

---

## Enterprise SSO Scenarios

### Microsoft 365 / Azure AD (multi-step) (not tested by me)

Microsoft shows username first, then reveals the password field after clicking Next.
webator detects that the password field is not yet visible and clicks the intermediate
submit automatically.

```json
{
  "auth_start_url":  "https://login.microsoftonline.com",
  "auth_done_url":   "https://portal.office.com",
  "navigate_url":    "https://portal.office.com/onedrive",
  "username_selector": "input[type='email']",
  "username_value":    "alice@corp.onmicrosoft.com",
  "password_selector": "input[type='password']",
  "password_value":    "P@ssw0rd!",
  "submit_selector":   "input[type='submit']",
  "totp_secret":    "YOUR_TOTP_SECRET",
  "totp_selector":  "input[name='otc']",
  "totp_submit_selector": "input[type='submit']",
  "totp_step":      2,
  "wait_after_submit_ms": 2000,
  "timeout": 120,
  "wait_overrides": {
    "password": { "timeout_ms": 15000 },
    "totp":     { "timeout_ms": 20000 }
  }
}
```

### Okta (not tested by me)

```json
{
  "auth_start_url":  "https://your-org.okta.com",
  "auth_done_url":   "https://your-org.okta.com/app/UserHome",
  "navigate_url":    "https://internal.app.example.com",
  "username_selector": "#okta-signin-username",
  "username_value":    "alice@example.com",
  "password_selector": "#okta-signin-password",
  "password_value":    "s3cret!",
  "submit_selector":   "#okta-signin-submit",
  "totp_secret":    "YOUR_TOTP_SECRET",
  "totp_selector":  "input[name='answer']",
  "totp_step":      2,
  "timeout": 90
}
```

### ADFS (Active Directory Federation Services) (not tested by me)

```json
{
  "auth_start_url":  "https://adfs.corp.example.com/adfs/ls/",
  "auth_done_url":   "https://app.corp.example.com/",
  "navigate_url":    "https://app.corp.example.com/dashboard",
  "username_selector": "#userNameInput",
  "username_value":    "CORP\\alice",
  "password_selector": "#passwordInput",
  "password_value":    "C0rp!Pass",
  "submit_selector":   "#submitButton",
  "ignore_cert_errors": true,
  "timeout": 60
}
```

---

## Multi-Destination Mode

When you need webator to authenticate against several different systems and choose the target at launch time, define a `destinations` list in your config file. A Fyne GUI picker (or a numbered stdin prompt in `--headless` mode) appears before the browser starts.

If `--destination-tags` narrows the list to exactly **one** selectable URL, the picker is skipped entirely and that URL opens directly — useful for scripted invocations.

### Config structure

```json
{
  "username_value": "global-user",
  "password_value": "global-pass",
  "destinations": [
    {
      "name": "My App",
      "tag":  "myapp",
      "username_selector":    "#user",
      "password_selector":    "#pass",
      "submit_selector":      "button[type=submit]",
      "totp_secret":          "BASE32TOTPSECRET",
      "totp_selector":        "#otp",
      "totp_step":            2,
      "wait_after_submit_ms": 1000,
      "done_selector":        "#dashboard",
      "urls": [
        {
          "label":          "Production",
          "tag":            "myapp-prod",
          "auth_start_url": "https://prod.example.com",
          "auth_done_url":  "https://prod.example.com/home",
          "navigate_url":   "https://prod.example.com/home",
          "username_value": "prod-admin",
          "password_value": "prod-secret",
          "ignore_cert_errors": true
        }
      ]
    }
  ]
}
```

See [`multi-config.json`](./multi-config.json) for a full annotated example covering Zabbix, phpIPAM, and Microsoft 365 with per-category TOTP.

### Field precedence

Fields are merged in the following order — the highest level that provides a non-empty value wins:

```
--set  >  URL-level  >  Category-level  >  CLI flag  >  Environment variable  >  Root Config
```

| Field | Root config | Category (`destinations[]`) | URL (`destinations[].urls[]`) |
|-------|:-----------:|:---------------------------:|:-----------------------------:|
| `username_selector`   | ✓ | ✓ | ✓ |
| `username_value`      | ✓ | ✓ | ✓ |
| `password_selector`   | ✓ | ✓ | ✓ |
| `password_value`      | ✓ | ✓ | ✓ |
| `submit_selector`     | ✓ | ✓ | ✓ |
| `totp_submit_selector`| ✓ | ✓ | ✓ |
| `done_selector`       | ✓ | ✓ | ✓ |
| `totp_secret`         | ✓ | ✓ | ✓ |
| `totp_selector`       | ✓ | ✓ | ✓ |
| `totp_step`           | ✓ | ✓ | ✓ |
| `auth_stages`         | ✓ | ✓ | ✓ |
| `wait_after_submit_ms`| ✓ | ✓ | ✓ |
| `ignore_cert_errors`  | ✓ | ✓ | ✓ |
| `kiosk`               | ✓ | ✓ | ✓ |
| `kiosk_close_button`  | ✓ | ✓ | ✓ |
| `kiosk_close_button_label` | ✓ | ✓ | ✓ |
| `start_maximized`     | ✓ | ✓ | ✓ |
| `app_mode`            | ✓ | ✓ | ✓ |
| `auth_start_url`      | ✓ | — | ✓ |
| `auth_done_url`       | ✓ | — | ✓ |
| `navigate_url`        | ✓ | — | ✓ |

> **CLI flags** such as `--username-value` replace the root config, so a value at category or URL level still wins. Use `--set username_value=...` to override that as well.
> For boolean fields such as `ignore_cert_errors`, `kiosk`, `kiosk_close_button`, `start_maximized`, and `app_mode`, an explicit `false` at category or URL level overrides a root or category `true`.

### Tagging and filtering

Each category and URL can carry a `tag` string. The `--destination-tags` flag accepts a comma-separated list of tags to restrict what appears in the picker:

```bash
# Show every destination (no filter)
./webator --config multi-config.json

# Show only Zabbix entries in the picker
./webator --config multi-config.json --destination-tags "zabbix"

# Open Zabbix Prod immediately — single match, picker is skipped
./webator --config multi-config.json --destination-tags "zabbix-prod"

# Show two specific URLs in the picker
./webator --config multi-config.json --destination-tags "zabbix-prod,ipam-dev"
```

A category tag matches **all** of its child URLs. A URL tag matches only that one URL.

### Injecting credentials at runtime

```bash
WEBATOR_USERNAME=alice WEBATOR_PASSWORD=... ./webator --config multi-config.json
```

They apply to every destination that does not set its own values at category or URL level.

---

## TOTP: Step 1 vs Step 2

`totp_step` controls **when** the TOTP code is entered relative to the main submit click.

| Value | Behaviour |
|-------|-----------|
| `1` | TOTP field is filled **before** clicking submit (all fields on one page) |
| `2` *(default)* | Submit is clicked first; webator waits for the TOTP field to appear on the next step, then fills TOTP and clicks `totp_submit_selector` when set, otherwise `submit_selector` |

Most MFA flows (Microsoft, Okta) use step 2. Some older portals present all fields on a single page, requiring step 1.

---

## Login Stages

The username, password, and TOTP settings above cover logins in that order. For any other
order, describe the login page by page with `auth_stages`. Stages are configured in the JSON
file or in the **Login Stages** tab of `--edit-config`.

Example: VMware/Omnissa Horizon HTML Access with RADIUS first, then Active Directory, where
the username has to be entered twice:

```json
{
  "auth_start_url": "https://horizon.example.com/portal/webclient/index.html",
  "username_value": "alice",
  "password_value": "AD-password",
  "totp_secret": "JBSWY3DPEHPK3PXP",
  "timeout": 120,
  "auth_stages": [
    {
      "name": "RADIUS code",
      "fields": [
        { "selector": "#username", "value": "{{username}}" },
        { "selector": "#passcode", "value": "{{totp}}" }
      ],
      "submit_selector": "#loginButton"
    },
    {
      "name": "AD login",
      "fields": [
        { "selector": "#username", "value": "{{username}}" },
        { "selector": "#password", "value": "{{password}}" }
      ],
      "submit_selector": "#loginButton"
    },
    {
      "name": "Open desktop",
      "submit_selector": "//*[normalize-space(text())='My Desktop']"
    }
  ]
}
```

The same file is included as [`horizon-config.json`](./horizon-config.json). Its selectors are
placeholders and not tested against a real Horizon server: look up the real ones in the
browser's developer tools, because they can differ between versions.

### Stage settings

| Setting | Description |
|---------|-------------|
| `name` | Shown in the status line, logs, and errors |
| `fields` | Inputs to fill, in order. Each has a `selector` and a `value`. For a drop-down (`<select>`), the value is the text or value of the entry |
| `submit_selector` | Button to click afterwards. Webator waits until it is enabled. A stage without `fields` only clicks; leave it out for pages that submit by themselves |
| `wait_for` | Extra element that must be visible before the stage starts |
| `optional` | Skip the stage when a later one appears first, or when it does not show up within its timeout (10 seconds unless `timeout_ms` is set). Useful for disclaimers or a remembered MFA device |
| `manual` | Webator fills the fields that have a value, puts the cursor into the first one without, and waits for you to submit the page |
| `timeout_ms` | How long to wait for the stage, or how much time you have for a `manual` one. Default: `timeout` |
| `wait_after_submit_ms` | Extra pause after the click. Default: the global `wait_after_submit_ms` |

A `value` is plain text that may contain `{{username}}`, `{{password}}`, and `{{totp}}`, for
example `CORP\\{{username}}`. They insert `username_value`, `password_value`, and a fresh code
from `totp_secret`, so CLI flags and per-destination credentials keep working. A one-time code
is never submitted twice: if it was already used, webator waits for the next one.

### Typing the code yourself

To keep the second factor off the machine, or to use a push or hardware token, make that stage
manual and leave out `totp_secret`:

```json
{
  "name": "RADIUS code",
  "manual": true,
  "fields": [
    { "selector": "#username", "value": "{{username}}" },
    { "selector": "#passcode" }
  ]
}
```

### Good to know

- `timeout` limits one login attempt, including all stages and the time you need for manual ones.
- When `auth_stages` is set, the `*_selector` settings for username, password, TOTP, and submit, as well as `totp_step`, are ignored.
- If two consecutive pages use the same selectors, webator waits until the first form is gone or has been cleared. If a rejected code shows the same form again, it cannot tell the pages apart. Set `wait_for` to something only the second page has, so that the password is not typed into the code form.
- Destinations and URLs can have their own `auth_stages`, which replace the inherited list as a whole. An empty list (`[]`) switches back to the simple login.
- Stages are not available in `--webview` mode. Manual stages need a visible browser.

---

## All CLI Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--config` | *(none)* | Path to JSON config file, or `-` for standard input |
| `--check-config` | `false` | Check the configuration, including every destination, and exit. The exit code is 1 when something is wrong |
| `--set` | *(none)* | Set any config key, for example `--set timeout=90`. Can be repeated, wins over everything else |
| `--version` | `false` | Print the version and exit |
| `--edit-config` | *(none)* | Open the GUI config editor for the given JSON file and exit |
| `--debug` | `false` | Write logs to stdout in human-readable format instead of JSON log file |
| `--auth-start-url` | **required** | URL where the login flow begins |
| `--auth-done-url` | *(none)* | URL substring that signals successful login |
| `--navigate-url` | *(none)* | URL to open after authentication (enables full-auto mode when combined with `--auth-done-url`) |
| `--username-selector` | *(none)* | CSS or XPath selector for the username input |
| `--username-value` | *(none)* | Username / email to type |
| `--password-selector` | *(none)* | CSS or XPath selector for the password input |
| `--password-value` | *(none)* | Password to type. Visible in the process list, prefer `WEBATOR_PASSWORD` |
| `--password-stdin` | `false` | Read the password from the first line of standard input |
| `--totp-secret` | *(none)* | Base32-encoded TOTP secret (RFC 6238) |
| `--totp-selector` | *(none)* | CSS or XPath selector for the TOTP input |
| `--totp-submit-selector` | *(none)* | CSS or XPath selector for the TOTP submit button in `totp_step=2`; falls back to `--submit-selector` |
| `--totp-step` | `2` | `1` = before submit, `2` = after submit |
| `--submit-selector` | *(none)* | CSS or XPath selector for the submit button |
| `--done-selector` | *(none)* | CSS or XPath selector whose appearance confirms login success |
| `--browser-path` | *(auto-detect)* | Explicit path to the Chrome or Edge binary |
| `--headless` | `false` | Run browser without a visible window |
| `--viewport-width` | `1920` | Viewport width in pixels |
| `--viewport-height` | `1080` | Viewport height in pixels |
| `--user-agent` | the browser's own | Browser User-Agent string |
| `--kiosk` | `false` | Run the browser in kiosk/fullscreen mode |
| `--close-button` | auto | Show an injected Close button in kiosk, app, or normal browser mode; enabled by default only in kiosk mode |
| `--close-button-label` | `Close` | Text label for the injected Close button |
| `--close-button-position` | `top-right` | Position: `top-left`, `top-right`, `bottom-left`, or `bottom-right` |
| `--close-button-swap-position` | `false` | Let a right-click or press-and-hold move the Close button to the opposite side |
| `--kiosk-close-button*` | legacy aliases | Backward-compatible aliases for the corresponding `--close-button*` flags |
| `--browser-controls` | `false` | Show injected back, forward, and refresh controls |
| `--browser-controls-position` | `top-left` | Position: `top-left`, `top-right`, `bottom-left`, or `bottom-right` |
| `--browser-controls-swap-position` | `false` | Let a right-click or press-and-hold move controls to the opposite side |
| `--start-maximized` | `false` | Start the browser window maximized, including in app mode |
| `--app-mode` | `true` | Open the browser in app mode: no address bar, tabs, or toolbar. Uses Chrome's `--app=URL` under the hood. |
| `--webview` | `false` | Render the auth page in an embedded webview instead of using an external browser |
| `--webview-title` | *(none)* | Explicit title for the embedded webview window |
| `--incognito` | `false` | Open the browser in an incognito/private session |
| `--disable-context-menu` | `true` | Disable the browser context menu |
| `--disable-dev-tools` | `true` | Prevent opening developer tools |
| `--disable-features` | `DevTools` | Additional browser features to disable |
| `--kiosk-printing` | `true` | Enable kiosk-friendly printing behavior |
| `--disable-pinch` | `true` | Disable pinch/zoom gestures |
| `--overscroll-history-navigation` | `0` | Swipe to go back or forward: `0` = off, `1` = on, `2` = touchscreen only |
| `--pull-to-refresh` | `0` | Pull to refresh: `0` = off, `1` = on, `2` = touchscreen only |
| `--disable-touch-adjustment` | `true` | Disable touch adjustment UI |
| `--disable-translate` | `true` | Disable browser translation prompts |
| `--edge-kiosk-type` | `fullscreen` | Edge kiosk type when using `--kiosk` |
| `--no-first-run` | `true` | Disable first-run browser checks |
| `--no-default-browser-check` | `true` | Disable default browser check |
| `--proxy` | *(none)* | Proxy URL (e.g. `http://proxy.corp:8080`) |
| `--ignore-cert-errors` | `false` | Ignore TLS/SSL certificate errors |
| `--timeout` | `60` | Timeout in seconds for one login attempt, `0` for no limit |
| `--retry-count` | `3` | Number of retry attempts after failure. A login that timed out after the password was submitted is not repeated, so that accounts are not locked |
| `--retry-delay-ms` | `1500` | Delay between retries in milliseconds |
| `--log-level` | `info` | Log level: `debug`, `info`, `warn`, `error` |
| `--log-file` | `$TMPDIR/browser-automation.log` | Path to the JSON log file |
| `--wait-after-submit-ms` | `0` | Extra wait in ms after clicking submit |
| `--poll-interval-ms` | `250` | Polling interval for element visibility checks |
| `--destination-tags` | *(none)* | Comma-separated tags to restrict the destination picker (e.g. `zabbix,ipam-prod`). If the filter yields a single URL, the picker is skipped and that URL opens directly. |

### Selector syntax

| Prefix | Interpreted as |
|--------|---------------|
| `/`, `./`, `.//` or `(` | XPath, for example `//button`, `/html/body/form` or `(//button)[2]` |
| Anything else | CSS selector, for example `#id` |

### Per-step timeout overrides (config file only)

```json
"wait_overrides": {
  "username": { "timeout_ms": 10000 },
  "password": { "timeout_ms": 15000 },
  "totp":     { "timeout_ms": 30000 }
}
```

---

## Logging

| Mode | Format | Destination |
|------|--------|-------------|
| Normal | JSON (structured) | `--log-file` (default: `$TMPDIR/browser-automation.log`) |
| `--debug` | Human-readable text | stdout |

No output is printed to the console during normal operation.

---

## Releases

A push to `main` runs the tests on Linux, macOS, and Windows. If they pass, the version in
[`FyneApp.toml`](./FyneApp.toml) is built for all platforms and published on the
[Releases](../../releases) page. A version that already exists is never overwritten: to publish
a new one, increase `Version` in `FyneApp.toml`.

Dependabot opens weekly pull requests with new package versions. The tests run on them as well,
and merging them is a manual step.

---

## License

[MIT](LICENSE)
