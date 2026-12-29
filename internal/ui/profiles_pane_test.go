package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/USAREUR-AF/goat-client/internal/ipc"
)

// seedProfiles sets up a fakeClient with two stored profiles, the
// first marked active. Mirrors the verdict-gate scenario: at least
// two profiles in one install, one switchable to the other.
func seedProfiles(c *fakeClient) {
	now := time.Date(2026, 5, 21, 10, 0, 0, 0, time.UTC)
	c.profiles = []ipc.ProfileInfo{
		{Name: "Goat Prod", Slug: "goat-prod", Mode: "combined", Site: "zagros-a", ExpiresAt: now.AddDate(1, 0, 0), CreatedAt: now, UpdatedAt: now, Active: true},
		{Name: "Vega Dev", Slug: "vega-dev", Mode: "netbird-only", Site: "lab-dev", ExpiresAt: now.AddDate(0, 6, 0), CreatedAt: now, UpdatedAt: now, Active: false},
	}
}

func TestProfilesPane_InitialState(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	if !p.switchBtn.Disabled() || !p.replaceBtn.Disabled() || !p.renameBtn.Disabled() || !p.removeBtn.Disabled() {
		t.Errorf("buttons must be disabled before a selection is made: switch=%v replace=%v rename=%v remove=%v",
			p.switchBtn.Disabled(), p.replaceBtn.Disabled(), p.renameBtn.Disabled(), p.removeBtn.Disabled())
	}
}

// TestProfilesPane_RefreshPopulatesList exercises the read-only
// path: list profiles, render rows, no buttons enabled until the
// user selects something.
func TestProfilesPane_RefreshPopulatesList(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	seedProfiles(fc)
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	p.Refresh()
	// Refresh runs synchronously here (no goroutines in Refresh
	// itself). The list rebuild happens through fyne.Do but in the
	// test app that resolves on the same goroutine.
	if len(p.profiles) != 2 {
		t.Fatalf("p.profiles len = %d, want 2", len(p.profiles))
	}
	if !p.profiles[0].Active || p.profiles[1].Active {
		t.Errorf("active flags wrong: %+v", p.profiles)
	}
}

// TestProfilesPane_SwitchInvokesIPC drives the switch action and
// confirms the IPC client receives the target slug. The fakeClient
// records SetActiveProfile calls; we assert the recorded slug
// matches the selection.
func TestProfilesPane_SwitchInvokesIPC(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	seedProfiles(fc)
	fc.setActiveReply = &ipc.ProfileInfo{Name: "Vega Dev", Slug: "vega-dev", Active: true}
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	p.Refresh()
	p.selectedIdx = 1 // select inactive Vega Dev
	p.updateButtonState()
	if p.switchBtn.Disabled() {
		t.Fatal("switchBtn should be enabled for the inactive selection")
	}
	done := make(chan struct{}, 1)
	p.refreshDoneForTest = done
	p.switchToSelected()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("switchToSelected did not complete within 2s")
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if len(fc.setActiveCalls) != 1 || fc.setActiveCalls[0] != "vega-dev" {
		t.Errorf("setActiveCalls = %v, want [vega-dev]", fc.setActiveCalls)
	}
}

// TestProfilesPane_SwitchSurfacesError covers the failure path —
// the daemon returns an error (the actively-running profile failed
// to tear down, target profile is gone, etc.). The pane should
// surface the error via the status label without disabling itself
// permanently.
func TestProfilesPane_SwitchSurfacesError(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	seedProfiles(fc)
	fc.setActiveErr = errors.New("switch failed")
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	p.Refresh()
	p.selectedIdx = 1
	p.updateButtonState()
	done := make(chan struct{}, 1)
	p.refreshDoneForTest = done
	p.switchToSelected()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("switchToSelected did not complete within 2s")
	}
	if !strings.Contains(p.status.Text, "switch failed") {
		t.Errorf("status.Text = %q, want substring %q", p.status.Text, "switch failed")
	}
}

// TestProfilesPane_RemoveInvokesIPC covers the destructive path —
// fakeClient records the slug; the pane must NOT touch any other
// slug. Encodes the clobber-resistance gate at the UI layer.
func TestProfilesPane_RemoveInvokesIPC(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	seedProfiles(fc)
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	// No window → doRemove bypasses the confirm dialog. The headless
	// fast-path is what the tests target.
	p.SetWindow(nil)
	_ = p.Content()
	p.Refresh()
	p.selectedIdx = 1
	p.updateButtonState()
	done := make(chan struct{}, 1)
	p.refreshDoneForTest = done
	p.removeSelected()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("removeSelected did not complete within 2s")
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if len(fc.removeProfileCalls) != 1 || fc.removeProfileCalls[0] != "vega-dev" {
		t.Errorf("removeProfileCalls = %v, want [vega-dev]", fc.removeProfileCalls)
	}
}

func TestProfilesPane_ReplaceInactiveInvokesIPCWithoutSwitching(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	seedProfiles(fc)
	fc.addProfileReply = &ipc.ProfileInfo{Name: "Vega Dev", Slug: "vega-dev", Mode: "netbird-only", Active: false}
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	p.Refresh()
	p.selectedIdx = 1 // inactive Vega Dev
	p.updateButtonState()
	if p.replaceBtn.Disabled() {
		t.Fatal("replaceBtn should be enabled for an inactive selection")
	}

	target, ok := p.selectedProfile()
	if !ok {
		t.Fatal("expected a selected profile")
	}
	raw := makeTestBundle(t)
	done := make(chan struct{}, 1)
	p.refreshDoneForTest = done
	p.replaceProfileWithBytes(target, raw)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("replaceProfileWithBytes did not complete within 2s")
	}

	fc.mu.Lock()
	defer fc.mu.Unlock()
	if len(fc.setActiveCalls) != 0 {
		t.Errorf("replace must not switch/activate profile; setActiveCalls = %v", fc.setActiveCalls)
	}
	if len(fc.addProfileCalls) != 1 {
		t.Fatalf("addProfileCalls len = %d, want 1", len(fc.addProfileCalls))
	}
	got := fc.addProfileCalls[0]
	if got.Name != "Vega Dev" || got.Mode != "" || !got.Replace || got.SetActive {
		t.Errorf("AddProfileRequest = %+v, want Name=Vega Dev Mode=\"\" Replace=true SetActive=false", got)
	}
	if len(got.BundleBytes) != len(raw) {
		t.Errorf("BundleBytes len = %d, want %d", len(got.BundleBytes), len(raw))
	}
}

func TestProfilesPane_ReplaceTargetsCapturedProfileAcrossRefresh(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	seedProfiles(fc)
	fc.addProfileReply = &ipc.ProfileInfo{Name: "Vega Dev", Slug: "vega-dev", Mode: "netbird-only", Active: false}
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	p.Refresh()
	p.selectedIdx = 1 // inactive Vega Dev
	p.updateButtonState()

	target, ok := p.selectedProfile()
	if !ok || target.Name != "Vega Dev" {
		t.Fatalf("selectedProfile() = (%+v, %v), want Vega Dev", target, ok)
	}

	// Insert a profile that sorts before Vega Dev while the picker would be open.
	now := time.Date(2026, 5, 21, 10, 0, 0, 0, time.UTC)
	fc.mu.Lock()
	fc.profiles = append([]ipc.ProfileInfo{
		{Name: "Alpha Lab", Slug: "alpha-lab", Mode: "wg-cp0-only", Site: "lab-a", ExpiresAt: now.AddDate(1, 0, 0), Active: false},
	}, fc.profiles...)
	fc.mu.Unlock()
	p.Refresh()

	// Confirm the list index now points at a different profile.
	if shifted, ok := p.selectedProfile(); !ok || shifted.Name == target.Name {
		t.Fatalf("expected selected index to shift after Refresh; got (%+v, %v)", shifted, ok)
	}

	raw := makeTestBundle(t)
	done := make(chan struct{}, 1)
	p.refreshDoneForTest = done
	p.replaceProfileWithBytes(target, raw)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("replaceProfileWithBytes did not complete within 2s")
	}

	fc.mu.Lock()
	defer fc.mu.Unlock()
	if len(fc.addProfileCalls) != 1 {
		t.Fatalf("addProfileCalls len = %d, want 1", len(fc.addProfileCalls))
	}
	got := fc.addProfileCalls[0]
	if got.Name != "Vega Dev" {
		t.Errorf("AddProfileRequest.Name = %q, want %q", got.Name, "Vega Dev")
	}
	if got.Mode != "" {
		t.Errorf("AddProfileRequest.Mode = %q, want empty so daemon preserves stored mode", got.Mode)
	}
	if !got.Replace || got.SetActive {
		t.Errorf("AddProfileRequest Replace=%v SetActive=%v, want true/false", got.Replace, got.SetActive)
	}
}

func TestProfilesPane_ReplaceSurfacesError(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	seedProfiles(fc)
	fc.addProfileErr = errors.New("bundle expired")
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	p.Refresh()
	p.selectedIdx = 1
	p.updateButtonState()

	target, ok := p.selectedProfile()
	if !ok {
		t.Fatal("expected a selected profile")
	}
	done := make(chan struct{}, 1)
	p.refreshDoneForTest = done
	p.replaceProfileWithBytes(target, makeTestBundle(t))
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("replaceProfileWithBytes did not complete within 2s")
	}
	if !strings.Contains(p.status.Text, "bundle expired") {
		t.Errorf("status.Text = %q, want substring %q", p.status.Text, "bundle expired")
	}
	if p.replaceBtn.Disabled() {
		t.Error("replaceBtn must be re-enabled after daemon rejection")
	}
}

func TestProfilesPane_ReplaceInvalidPreviewDoesNotCallIPC(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	seedProfiles(fc)
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	p.Refresh()
	p.selectedIdx = 1
	p.updateButtonState()

	target, ok := p.selectedProfile()
	if !ok {
		t.Fatal("expected a selected profile")
	}
	done := make(chan struct{}, 1)
	p.refreshDoneForTest = done
	p.replaceProfileWithBytes(target, []byte{0x01, 0x02, 0x03})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("replaceProfileWithBytes did not signal done on invalid preview")
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if len(fc.addProfileCalls) != 0 {
		t.Errorf("invalid bundle must not call AddProfile; got %d calls", len(fc.addProfileCalls))
	}
}

func TestProfilesPane_ExpiredRowLabel(t *testing.T) {
	app := test.NewTempApp(t)
	fc := newFakeClient()
	now := time.Now().UTC()
	fc.profiles = []ipc.ProfileInfo{
		{Name: "Fresh", Slug: "fresh", Mode: "combined", Site: "site-a", ExpiresAt: now.Add(48 * time.Hour), Active: true},
		{Name: "Stale", Slug: "stale", Mode: "netbird-only", Site: "site-b", ExpiresAt: now.Add(-48 * time.Hour), Active: false},
	}
	w := app.NewWindow("test")
	t.Cleanup(w.Close)

	p := newProfilesPane(fc)
	p.SetWindow(w)
	_ = p.Content()
	p.Refresh()

	lbl0 := widget.NewLabel("")
	p.list.UpdateItem(0, lbl0)
	if !strings.Contains(lbl0.Text, "(expires ") {
		t.Errorf("fresh row label = %q, want '(expires '", lbl0.Text)
	}
	lbl1 := widget.NewLabel("")
	p.list.UpdateItem(1, lbl1)
	if !strings.Contains(lbl1.Text, "(expired ") {
		t.Errorf("expired row label = %q, want '(expired '", lbl1.Text)
	}
}
