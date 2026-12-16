package main

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
)

func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if condition() {
			return
		}
	}
	t.Fatalf("%s did not happen", what)
}

func TestStatusWindow(t *testing.T) {
	cfg := defaultConfig()
	cfg.AuthStartURL = "https://" + strings.Repeat("a", 80)
	gui := newStatusWindow(test.NewTempApp(t), &cfg, true)
	if text := []rune(gui.authURLLabel.Text); len(text) != 52 || text[51] != '…' {
		t.Fatalf("unexpected address: %s", string(text))
	}
	gui.UpdateInfoLabels("https://b", "alice")
	gui.SetStatus("Filling credentials...")
	eventually(t, "the update", func() bool {
		return gui.authURLLabel.Text == "https://b" && gui.userLabel.Text == "alice" && gui.statusLabel.Text == "Filling credentials..."
	})
	gui.SetError(errors.New("no browser"))
	eventually(t, "the error", func() bool { return gui.statusLabel.Text == "Error: no browser" })
	gui.SetDone()
	eventually(t, "the end", func() bool { return gui.statusLabel.Text == "Session active" })

	logger := gui.Logger().With(slog.String("a", "1"))
	logger.Debug("could not unmarshal event")
	logger.Info("hello", slog.Int("b", 2))
	eventually(t, "the log line", func() bool {
		return strings.HasSuffix(gui.logLabel.Text, "INFO hello a=1 b=2") && !strings.Contains(gui.logLabel.Text, "unmarshal")
	})
	for range 600 {
		logger.Info("x")
	}
	gui.mu.Lock()
	defer gui.mu.Unlock()
	if len(gui.logLines) != 500 {
		t.Fatalf("%d log lines are kept", len(gui.logLines))
	}
}

func TestDestinationPicker(t *testing.T) {
	cfg := defaultConfig()
	cfg.Destinations = []Destination{{Name: "Monitoring", URLs: []DestinationURL{{Label: "One"}, {Label: "Two"}}}}
	gui := newStatusWindow(test.NewTempApp(t), &cfg, false)
	chosen := make(chan string)
	go func() {
		url, parent := gui.ShowDestinationPicker(buildPickerEntries(cfg.Destinations))
		chosen <- parent.Name + "/" + url.Label
	}()
	eventually(t, "the list", func() bool { return gui.window.Content() != gui.statusContent })
	tapButton(t, gui.window.Content(), "Two")
	if got := <-chosen; got != "Monitoring/Two" {
		t.Fatalf("got %s", got)
	}
	if gui.window.Content() != gui.statusContent {
		t.Fatal("the status view did not come back")
	}
}
