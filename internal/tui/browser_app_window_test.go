package tui

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Zen1th53/marshal/internal/browser"
)

// Every way the terminal opens the Board goes through the app-window opener,
// and MARSHAL_WEB_OPEN=0 stops it before a browser is started.
func TestBoardOpensThroughTheAppWindowOpener(t *testing.T) {
	if reflect.ValueOf(launchArchitectureBrowser).Pointer() != reflect.ValueOf(browser.OpenApp).Pointer() {
		t.Fatal("the Board does not open through browser.OpenApp")
	}
	launch, getenv := launchArchitectureBrowser, v2Getenv
	t.Cleanup(func() { launchArchitectureBrowser, v2Getenv = launch, getenv })
	const link = "http://127.0.0.1:12345/?t=fixture-board-key"
	var opened []string
	launchArchitectureBrowser = func(_ context.Context, url string) error { opened = append(opened, url); return nil }
	v2Getenv = func(string) string { return "" }
	if err := webBoardOpen(t.Context(), link); err != nil || !reflect.DeepEqual(opened, []string{link}) {
		t.Fatalf("opened %q, error %v", opened, err)
	}
	opened = nil
	v2Getenv = func(k string) string {
		if k == "MARSHAL_WEB_OPEN" {
			return "0"
		}
		return ""
	}
	if err := webBoardOpen(t.Context(), link); !errors.Is(err, errBrowserKeptClosed) || len(opened) != 0 {
		t.Fatalf("MARSHAL_WEB_OPEN=0 opened %q, error %v", opened, err)
	}
}
