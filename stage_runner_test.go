package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/pquerna/otp/totp"
)

const testTOTPSecret = "JBSWY3DPEHPK3PXP"

// loginSite is a small portal modelled on a RADIUS + Active Directory login.
// It records every submitted form as "form:user:secret".
type loginSite struct {
	*httptest.Server
	mu        sync.Mutex
	submitted []string
	failFirst bool // reject the first one-time code
}

func (s *loginSite) record(entry string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.submitted = append(s.submitted, entry)
	return len(s.submitted)
}

func (s *loginSite) log() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.submitted...)
}

func newLoginSite(t *testing.T) *loginSite {
	site := &loginSite{}
	routes := map[string]http.HandlerFunc{} // go.mod predates "METHOD /path" patterns in ServeMux
	handle := func(route string, handler http.HandlerFunc) { routes[route] = handler }
	page := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, body)
		}
	}
	// Separate pages. The username is not carried over to the second form.
	handle("GET /radius", page(`<form method="post"><input id="username" name="u"><input id="passcode" name="s"><button id="go">Next</button></form>`))
	handle("POST /radius", func(w http.ResponseWriter, r *http.Request) {
		count := site.record("radius:" + r.FormValue("u") + ":" + r.FormValue("s"))
		if site.failFirst && count == 1 {
			http.Redirect(w, r, "/radius", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/ad", http.StatusSeeOther)
	})
	handle("GET /ad", page(`<form method="post"><input id="username" name="u"><input id="password" type="password" name="s">
		<select id="domain" name="d"><option value="1">OTHER</option><option value="2">CORP</option></select><button id="go">Login</button></form>`))
	handle("POST /ad", func(w http.ResponseWriter, r *http.Request) {
		site.record("ad:" + r.FormValue("u") + ":" + r.FormValue("s") + ":" + r.FormValue("d"))
		http.Redirect(w, r, "/desktops", http.StatusSeeOther)
	})
	// Password first, code on the next page.
	handle("GET /ad-first", page(`<form method="post"><input id="username" name="u"><input id="password" name="s"><button id="go">Login</button></form>`))
	handle("POST /ad-first", func(w http.ResponseWriter, r *http.Request) {
		site.record("ad:" + r.FormValue("u") + ":" + r.FormValue("s"))
		http.Redirect(w, r, "/code", http.StatusSeeOther)
	})
	handle("GET /code", page(`<form method="post"><input id="passcode" name="s"><button id="go">Verify</button></form>`))
	handle("POST /code", func(w http.ResponseWriter, r *http.Request) {
		site.record("radius::" + r.FormValue("s"))
		http.Redirect(w, r, "/desktops", http.StatusSeeOther)
	})
	handle("GET /desktops", page(`<a id="desktop" href="/session">My desktop</a>`))
	handle("GET /session", page(`<h1 id="session">Connected</h1>`))
	handle("POST /record", func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		site.record(string(body))
	})
	// Single-page app: the second form reuses the very same inputs, the answer
	// takes a while, and the button is disabled until both inputs are filled.
	handle("GET /spa", page(`<input id="username"><input id="secret"><button id="go" disabled>Login</button>
		<script>
		var forms = ['radius', 'ad'], current = 0;
		var user = document.getElementById('username'), secret = document.getElementById('secret'), go = document.getElementById('go');
		document.addEventListener('input', function(){ go.disabled = !(user.value && secret.value); });
		go.onclick = async function(){
			await fetch('/record', {method: 'POST', body: forms[current] + ':' + user.value + ':' + secret.value});
			setTimeout(function(){
				if (++current === forms.length) { document.body.innerHTML = '<h1 id="session">Connected</h1>'; return; }
				user.value = ''; secret.value = ''; go.disabled = true;
			}, 800);
		};
		</script>`))
	site.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handler, ok := routes[r.Method+" "+r.URL.Path]; ok {
			handler(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(site.Close)
	return site
}

// stageBrowser starts a real headless browser, or skips the test without one.
func stageBrowser(t *testing.T, cfg *Config) (context.Context, *slog.Logger) {
	if testing.Short() {
		t.Skip("needs a browser")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	path, err := findBrowser(cfg, logger)
	if err != nil {
		if os.Getenv("WEBATOR_TEST_REQUIRE_BROWSER") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	headless := *cfg
	headless.Headless = true
	ctx, cancel, err := launchBrowser(context.Background(), &headless, path, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	ctx, stop := context.WithTimeout(ctx, 75*time.Second)
	t.Cleanup(stop)
	return ctx, logger
}

func stageConfig(start string, stages ...AuthStage) *Config {
	cfg := defaultConfig()
	cfg.AuthStartURL = start
	cfg.UsernameValue = "alice"
	cfg.PasswordValue = `p"a'ss\{{username}}`
	cfg.TOTPSecret = testTOTPSecret
	cfg.Timeout = 15
	cfg.RetryCount = 0
	cfg.PollIntervalMs = 50
	cfg.AuthStages = stages
	return &cfg
}

func form(name, secretSelector, secret string) AuthStage {
	return AuthStage{
		Name:           name,
		Fields:         []StageField{{"#username", "{{username}}"}, {secretSelector, secret}},
		SubmitSelector: "#go",
	}
}

func runStages(ctx context.Context, cfg *Config, logger *slog.Logger, statusFn func(string)) error {
	runner := &loginRun{cfg: cfg, logger: logger, statusFn: statusFn}
	if err := chromedp.Do(ctx, chromedp.Navigate(cfg.AuthStartURL)); err != nil {
		return err
	}
	return runner.runStages(ctx)
}

func ignoreStatus(string) {}

// checkLog compares the submitted forms; "CODE" stands for a valid TOTP code.
func checkLog(t *testing.T, got []string, want ...string) {
	t.Helper()
	for i, entry := range got {
		parts := strings.Split(entry, ":")
		if parts[0] == "radius" && totp.Validate(parts[len(parts)-1], testTOTPSecret) {
			parts[len(parts)-1] = "CODE"
			got[i] = strings.Join(parts, ":")
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("submitted forms:\n got %q\nwant %q", got, want)
	}
}

func TestStagesRadiusThenADThenDesktop(t *testing.T) {
	site := newLoginSite(t)
	ad := form("AD", "#password", "{{password}}")
	ad.Fields = append(ad.Fields, StageField{"#domain", "CORP"})
	cfg := stageConfig(site.URL+"/radius", form("RADIUS", "#passcode", "{{totp}}"), ad,
		AuthStage{Name: "Desktop", SubmitSelector: "//a[contains(., 'My desktop')]"})
	cfg.AuthDoneURL = site.URL + "/session"
	cfg.NavigateURL = site.URL + "/session"
	ctx, logger := stageBrowser(t, cfg)

	if err := runAuth(ctx, cfg, logger, ignoreStatus); err != nil {
		t.Fatal(err)
	}
	checkLog(t, site.log(), "radius:alice:CODE", `ad:alice:p"a'ss\{{username}}:2`)
}

func TestStagesSinglePageAppReusingInputs(t *testing.T) {
	site := newLoginSite(t)
	cfg := stageConfig(site.URL+"/spa", form("RADIUS", "#secret", "{{totp}}"), form("AD", "#secret", "{{password}}"),
		AuthStage{Name: "Session", WaitFor: "#session"})
	ctx, logger := stageBrowser(t, cfg)

	if err := runStages(ctx, cfg, logger, ignoreStatus); err != nil {
		t.Fatal(err)
	}
	checkLog(t, site.log(), "radius:alice:CODE", `ad:alice:p"a'ss\{{username}}`)

	leftover, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`'__webatorForm' in window`))
	if err != nil {
		t.Fatal(err)
	}
	if leftover {
		t.Fatal("typed values were left behind in the page")
	}
}

func TestStagesSkipOptional(t *testing.T) {
	site := newLoginSite(t)
	// Much longer than the login takes, even on a slow machine. Waiting for it
	// to run out would be unmistakable.
	const optionalTimeout = 60 * time.Second
	disclaimer := AuthStage{Name: "Disclaimer", SubmitSelector: "#accept", Optional: true, TimeoutMs: int(optionalTimeout.Milliseconds())}
	late := AuthStage{Name: "Late", SubmitSelector: "#accept", Optional: true, TimeoutMs: 300}
	cfg := stageConfig(site.URL+"/ad", disclaimer, form("AD", "#password", "x"), late)
	ctx, logger := stageBrowser(t, cfg)

	start := time.Now()
	if err := runStages(ctx, cfg, logger, ignoreStatus); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed >= optionalTimeout {
		t.Fatalf("optional stages were waited for too long: %s", elapsed)
	}
	checkLog(t, site.log(), "ad:alice:x:1")
}

func TestStagesMissingStageFails(t *testing.T) {
	site := newLoginSite(t)
	stage := form("AD", "#password", "x")
	stage.TimeoutMs = 300
	cfg := stageConfig(site.URL+"/radius", stage)
	ctx, logger := stageBrowser(t, cfg)

	err := runStages(ctx, cfg, logger, ignoreStatus)
	if err == nil || !strings.Contains(err.Error(), `stage "AD" did not appear`) {
		t.Fatalf("unexpected result: %v", err)
	}
	checkLog(t, site.log())
}

// The user types the code; webator must wait, then continue with the password.
func TestStagesManual(t *testing.T) {
	for _, test := range []struct{ path, secret string }{{"/radius", "#passcode"}, {"/spa", "#secret"}} {
		t.Run(test.path, func(t *testing.T) {
			site := newLoginSite(t)
			manual := form("RADIUS", test.secret, "")
			manual.Manual, manual.SubmitSelector = true, ""
			next := form("AD", map[string]string{"/radius": "#password", "/spa": "#secret"}[test.path], "x")
			next.TimeoutMs = 500 // must not cut the user's time short
			cfg := stageConfig(site.URL+test.path, manual, next)
			ctx, logger := stageBrowser(t, cfg)

			userDone := make(chan error, 1)
			status := func(message string) {
				if !strings.HasPrefix(message, "Please complete") {
					return
				}
				go func() {
					time.Sleep(1200 * time.Millisecond)
					// Types into whatever has the focus.
					userDone <- chromedp.Do(ctx, chromedp.KeyEvent("123456"), chromedp.Sleep(200*time.Millisecond), chromedp.Click(chromedp.CSS("#go")))
				}()
			}
			if err := runStages(ctx, cfg, logger, status); err != nil {
				t.Fatal(err)
			}
			if err := <-userDone; err != nil {
				t.Fatal(err)
			}
			time.Sleep(300 * time.Millisecond)
			want := []string{"radius:alice:123456", "ad:alice:x"}
			if test.path == "/radius" {
				want[1] += ":1"
			}
			checkLog(t, site.log(), want...)
		})
	}
}

// A retry must not submit a one-time code the server has already seen.
func TestStagesRetryUsesFreshCode(t *testing.T) {
	site := newLoginSite(t)
	site.failFirst = true
	ad := form("AD", "#password", "x")
	ad.TimeoutMs = 500
	cfg := stageConfig(site.URL+"/radius", form("RADIUS", "#passcode", "{{totp}}"), ad)
	cfg.RetryCount = 1
	cfg.RetryDelayMs = 10
	cfg.Timeout = 5 // shorter than the wait for the next code
	cfg.AuthDoneURL = site.URL + "/desktops"
	cfg.NavigateURL = site.URL + "/session"
	ctx, logger := stageBrowser(t, cfg)

	if err := runAuth(ctx, cfg, logger, ignoreStatus); err != nil {
		t.Fatal(err)
	}
	log := site.log()
	if len(log) != 3 || log[0] == log[1] {
		t.Fatalf("expected two different codes and one AD login, got %q", log)
	}
}

// The server never answers with the next page. Submitting the same password
// again and again would lock the account.
func TestPasswordIsNotSubmittedAgainAfterTimeout(t *testing.T) {
	site := newLoginSite(t)
	for name, change := range map[string]func(*Config){
		"stages": func(c *Config) { c.AuthStages = []AuthStage{form("AD", "#password", "{{password}}")} },
		"simple": func(c *Config) {
			c.UsernameSelector, c.PasswordSelector, c.SubmitSelector = "#username", "#password", "#go"
		},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(site.log())
			cfg := stageConfig(site.URL + "/ad")
			change(cfg)
			cfg.Timeout, cfg.RetryCount, cfg.RetryDelayMs = 2, 3, 10
			cfg.AuthDoneURL, cfg.NavigateURL = site.URL+"/never", site.URL+"/session"
			ctx, logger := stageBrowser(t, cfg)
			err := runAuth(ctx, cfg, logger, ignoreStatus)
			if err == nil || !strings.Contains(err.Error(), "locking the account") {
				t.Fatalf("unexpected result: %v", err)
			}
			if count := len(site.log()) - before; count != 1 {
				t.Fatalf("the password was submitted %d times", count)
			}
		})
	}
}

// A page that is not there yet is retried, each attempt with its own timeout.
func TestRetriesGetTheirOwnTimeout(t *testing.T) {
	site := newLoginSite(t)
	cfg := stageConfig(site.URL + "/ad")
	cfg.UsernameSelector = "#missing"
	cfg.Timeout, cfg.RetryCount, cfg.RetryDelayMs = 1, 2, 10
	ctx, logger := stageBrowser(t, cfg)
	err := runAuth(ctx, cfg, logger, ignoreStatus)
	if err == nil || !strings.Contains(err.Error(), "failed after 3 attempt(s)") {
		t.Fatalf("unexpected result: %v", err)
	}
}

func TestSimpleLoginWithTOTP(t *testing.T) {
	for step, path := range map[int]string{1: "/radius", 2: "/ad-first"} {
		t.Run(path, func(t *testing.T) {
			site := newLoginSite(t)
			cfg := stageConfig(site.URL + path)
			cfg.UsernameSelector, cfg.TOTPSelector, cfg.SubmitSelector = "#username", "#passcode", "#go"
			cfg.TOTPStep = step
			want := []string{"radius:alice:CODE"}
			if step == 2 {
				cfg.PasswordSelector = "#password"
				want = []string{`ad:alice:p"a'ss\{{username}}`, "radius::CODE"}
			}
			cfg.AuthDoneURL, cfg.NavigateURL = site.URL+"/ad", site.URL+"/session"
			if step == 2 {
				cfg.AuthDoneURL = site.URL + "/desktops"
			}
			ctx, logger := stageBrowser(t, cfg)
			if err := runAuth(ctx, cfg, logger, ignoreStatus); err != nil {
				t.Fatal(err)
			}
			checkLog(t, site.log(), want...)
		})
	}
}

// The fixed sequence must keep working for existing configurations.
func TestLegacyLoginStillWorks(t *testing.T) {
	site := newLoginSite(t)
	cfg := stageConfig(site.URL + "/ad")
	cfg.UsernameSelector, cfg.PasswordSelector, cfg.SubmitSelector = "#username", "#password", "//button[@id='go']"
	cfg.AuthDoneURL = site.URL + "/desktops"
	cfg.NavigateURL = site.URL + "/session"
	ctx, logger := stageBrowser(t, cfg)

	if err := runAuth(ctx, cfg, logger, ignoreStatus); err != nil {
		t.Fatal(err)
	}
	checkLog(t, site.log(), `ad:alice:p"a'ss\{{username}}:1`)
}
