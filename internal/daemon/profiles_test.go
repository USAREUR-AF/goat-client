package daemon

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/USAREUR-AF/goat-client/internal/bundle"
	"github.com/USAREUR-AF/goat-client/internal/innermesh"
	"github.com/USAREUR-AF/goat-client/internal/ipc"
	"github.com/USAREUR-AF/goat-client/internal/mode"
	"github.com/USAREUR-AF/goat-client/internal/tunnel"
)

// newProfilesDaemon builds a Daemon with a fake tunnel + fake mesh +
// TrustRoots configured to accept the caller's signing key. Returns
// the Daemon + the dir paths so tests can persist + reopen.
func newProfilesDaemon(t *testing.T, roots *bundle.TrustRoots, initial mode.Mode) (*Daemon, string) {
	t.Helper()
	dir := t.TempDir()
	d, err := New(Config{
		BundlePath:        filepath.Join(dir, "bundle.cbor"),
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        roots,
		InitialMode:       initial,
		InnerMeshFactory:  func() innermesh.Mesh { return innermesh.NewFake() },
		TunnelFactory:     func() TunnelManager { return newFakeTunnel() },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d, dir
}

// reopenDaemon constructs a fresh Daemon against the same on-disk
// directory layout. Simulates a daemon restart for persistence tests.
func reopenDaemon(t *testing.T, dir string, roots *bundle.TrustRoots, initial mode.Mode) *Daemon {
	t.Helper()
	d, err := New(Config{
		BundlePath:        filepath.Join(dir, "bundle.cbor"),
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        roots,
		InitialMode:       initial,
		InnerMeshFactory:  func() innermesh.Mesh { return innermesh.NewFake() },
		TunnelFactory:     func() TunnelManager { return newFakeTunnel() },
	})
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if err := d.LoadPersistedBundle(); err != nil {
		t.Fatalf("LoadPersistedBundle: %v", err)
	}
	return d
}

// TestProfilesEmptyByDefault — a fresh daemon with no bundles
// reports an empty profile list. Verifies the multi-network IPC surface
// works against the empty case the GUI hits before first import.
func TestProfilesEmptyByDefault(t *testing.T) {
	_, _, _ = mintTestBundle(t, false, "").parsed, mintTestBundle, t.Helper // (silence unused warning shape)
	tb := mintTestBundle(t, true, "")
	d, _ := newProfilesDaemon(t, tb.roots, mode.Combined)
	ctx := context.Background()
	reply, err := d.ListProfiles(ctx)
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if len(reply.Profiles) != 0 {
		t.Errorf("ListProfiles len = %d, want 0 on fresh daemon", len(reply.Profiles))
	}
	getReply, err := d.GetActiveProfile(ctx)
	if err != nil {
		t.Fatalf("GetActiveProfile: %v", err)
	}
	if getReply.HasAny || getReply.Active.Slug != "" {
		t.Errorf("GetActiveProfile = %+v, want HasAny=false", getReply)
	}
}

// TestImportBundleAutoCreatesDefaultProfile — first ImportBundle on
// a fresh daemon lands a profile named "default" + sets it active.
// This is the v0.1.x-compat path: existing GUI flow Just Works.
func TestImportBundleAutoCreatesDefaultProfile(t *testing.T) {
	tb := mintTestBundle(t, true, "")
	d, _ := newProfilesDaemon(t, tb.roots, mode.WGCP0Only)
	ctx := context.Background()
	if _, err := d.ImportBundle(ctx, ipc.ImportBundleRequest{BundleBytes: tb.bytes}); err != nil {
		t.Fatalf("ImportBundle: %v", err)
	}
	reply, err := d.ListProfiles(ctx)
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if len(reply.Profiles) != 1 {
		t.Fatalf("expected 1 profile after import; got %d", len(reply.Profiles))
	}
	if reply.Profiles[0].Slug != "default" || !reply.Profiles[0].Active {
		t.Errorf("profile = %+v, want slug=default + Active=true", reply.Profiles[0])
	}
}

// TestImportBundleReplacesActiveProfile — second ImportBundle on a
// daemon with an active profile replaces that profile's bundle in
// place WITHOUT creating a new profile. v0.1.x single-bundle path.
func TestImportBundleReplacesActiveProfile(t *testing.T) {
	tb1 := mintTestBundle(t, true, "")
	d, _ := newProfilesDaemon(t, tb1.roots, mode.WGCP0Only)
	ctx := context.Background()
	if _, err := d.ImportBundle(ctx, ipc.ImportBundleRequest{BundleBytes: tb1.bytes}); err != nil {
		t.Fatalf("ImportBundle 1: %v", err)
	}
	// Mint a second bundle against the SAME trust roots — that
	// requires the same key, which the helper doesn't share. Work
	// around by adding the new bundle's key to the existing roots.
	tb2 := mintTestBundleWithRoots(t, true, "", tb1.roots)
	if _, err := d.ImportBundle(ctx, ipc.ImportBundleRequest{BundleBytes: tb2.bytes}); err != nil {
		t.Fatalf("ImportBundle 2: %v", err)
	}
	reply, _ := d.ListProfiles(ctx)
	if len(reply.Profiles) != 1 {
		t.Errorf("expected 1 profile (in-place replace); got %d: %+v", len(reply.Profiles), reply.Profiles)
	}
	// device-id of the second bundle is the same (testBundle helper
	// always uses "three-mode-smoke-device") — but the meta.json's
	// UpdatedAt should advance. We just confirm slug/active here;
	// the bytes-equality assertion is in the store's package test.
	if reply.Profiles[0].Slug != "default" || !reply.Profiles[0].Active {
		t.Errorf("profile = %+v, want slug=default + Active=true", reply.Profiles[0])
	}
}

// TestAddTwoProfilesAndSwitchUnder2s is the load-bearing verdict-gate
// regression. Two profiles in one daemon, switch between them, assert
// the round-trip completes in <2s with cached-creds (Fake innermesh).
func TestAddTwoProfilesAndSwitchUnder2s(t *testing.T) {
	tb1 := mintTestBundle(t, true, "http://mgmt.example.invalid")
	d, _ := newProfilesDaemon(t, tb1.roots, mode.Combined)
	ctx := context.Background()

	// First profile.
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "goat-prod",
		Mode:        string(mode.Combined),
		BundleBytes: tb1.bytes,
		SetActive:   true,
	}); err != nil {
		t.Fatalf("AddProfile 1: %v", err)
	}

	// Second profile against the same roots.
	tb2 := mintTestBundleWithRoots(t, true, "http://mgmt2.example.invalid", tb1.roots)
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "vega-dev",
		Mode:        string(mode.NetbirdOnly),
		BundleBytes: tb2.bytes,
	}); err != nil {
		t.Fatalf("AddProfile 2: %v", err)
	}

	// Now the switch — the gate is <2000ms.
	start := time.Now()
	reply, err := d.SetActiveProfile(ctx, ipc.SetActiveProfileRequest{Slug: "vega-dev"})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("SetActiveProfile: %v", err)
	}
	if reply.PreviousActive != "goat-prod" || !reply.Active.Active || reply.Active.Slug != "vega-dev" {
		t.Errorf("SetActiveProfile reply = %+v, want previous=goat-prod active=vega-dev", reply)
	}
	if elapsed > 2*time.Second {
		t.Errorf("switch round-trip = %s, want <2s", elapsed)
	}
	t.Logf("switch round-trip = %s", elapsed)

	// And switch back, also under 2s.
	start = time.Now()
	if _, err := d.SetActiveProfile(ctx, ipc.SetActiveProfileRequest{Slug: "goat-prod"}); err != nil {
		t.Fatalf("SetActiveProfile back: %v", err)
	}
	elapsed = time.Since(start)
	if elapsed > 2*time.Second {
		t.Errorf("switch-back round-trip = %s, want <2s", elapsed)
	}
}

// TestMultiProfilePersistAcrossRestart loads two profiles, sets one
// active, closes the daemon, reopens, and verifies both profiles +
// the active marker survive intact. Verdict-gate gate: "Profile
// config persists across goat-client restarts."
func TestMultiProfilePersistAcrossRestart(t *testing.T) {
	tb1 := mintTestBundle(t, true, "")
	d, dir := newProfilesDaemon(t, tb1.roots, mode.Combined)
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{Name: "alpha", Mode: string(mode.Combined), BundleBytes: tb1.bytes, SetActive: true}); err != nil {
		t.Fatalf("AddProfile alpha: %v", err)
	}
	tb2 := mintTestBundleWithRoots(t, true, "", tb1.roots)
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{Name: "beta", Mode: string(mode.WGCP0Only), BundleBytes: tb2.bytes}); err != nil {
		t.Fatalf("AddProfile beta: %v", err)
	}
	if _, err := d.SetActiveProfile(ctx, ipc.SetActiveProfileRequest{Slug: "beta"}); err != nil {
		t.Fatalf("SetActiveProfile beta: %v", err)
	}
	if err := d.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	// Reopen.
	d2 := reopenDaemon(t, dir, tb1.roots, mode.Combined)
	ctx2 := context.Background()
	reply, err := d2.ListProfiles(ctx2)
	if err != nil {
		t.Fatalf("ListProfiles after reopen: %v", err)
	}
	if len(reply.Profiles) != 2 {
		t.Fatalf("expected 2 profiles after reopen, got %d", len(reply.Profiles))
	}
	getReply, _ := d2.GetActiveProfile(ctx2)
	if !getReply.HasAny || getReply.Active.Slug != "beta" {
		t.Errorf("active after reopen = %+v, want slug=beta", getReply)
	}
}

// TestProfileSwitchDoesNotClobberInactive — the load-bearing
// clobber-resistance gate at the daemon layer. Switch the active
// profile back-and-forth 4 times; assert both profiles' bundles
// + modes survive intact.
func TestProfileSwitchDoesNotClobberInactive(t *testing.T) {
	tb1 := mintTestBundle(t, true, "")
	d, _ := newProfilesDaemon(t, tb1.roots, mode.Combined)
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{Name: "alpha", Mode: string(mode.Combined), BundleBytes: tb1.bytes, SetActive: true}); err != nil {
		t.Fatalf("AddProfile alpha: %v", err)
	}
	tb2 := mintTestBundleWithRoots(t, true, "", tb1.roots)
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{Name: "beta", Mode: string(mode.NetbirdOnly), BundleBytes: tb2.bytes}); err != nil {
		t.Fatalf("AddProfile beta: %v", err)
	}
	for _, slug := range []string{"beta", "alpha", "beta", "alpha"} {
		if _, err := d.SetActiveProfile(ctx, ipc.SetActiveProfileRequest{Slug: slug}); err != nil {
			t.Fatalf("SetActiveProfile %s: %v", slug, err)
		}
	}
	reply, err := d.ListProfiles(ctx)
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if len(reply.Profiles) != 2 {
		t.Fatalf("profiles len = %d, want 2", len(reply.Profiles))
	}
	for _, info := range reply.Profiles {
		if info.Slug == "alpha" && info.Mode != string(mode.Combined) {
			t.Errorf("alpha mode = %q, want %q (switching disturbed mode)", info.Mode, mode.Combined)
		}
		if info.Slug == "beta" && info.Mode != string(mode.NetbirdOnly) {
			t.Errorf("beta mode = %q, want %q (switching disturbed mode)", info.Mode, mode.NetbirdOnly)
		}
	}
}

// TestRemoveActiveProfileTearsDown — removing the active profile
// takes the legs down + clears the active marker. The GUI then
// prompts the user to pick a new active profile.
func TestRemoveActiveProfileTearsDown(t *testing.T) {
	tb := mintTestBundle(t, true, "")
	d, _ := newProfilesDaemon(t, tb.roots, mode.Combined)
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{Name: "only", Mode: string(mode.Combined), BundleBytes: tb.bytes, SetActive: true}); err != nil {
		t.Fatalf("AddProfile: %v", err)
	}
	if err := d.RemoveProfile(ctx, ipc.RemoveProfileRequest{Slug: "only"}); err != nil {
		t.Fatalf("RemoveProfile: %v", err)
	}
	getReply, _ := d.GetActiveProfile(ctx)
	if getReply.HasAny || getReply.Active.Slug != "" {
		t.Errorf("active after remove = %+v, want HasAny=false", getReply)
	}
}

// TestRenameDoesNotClobberBundle — rename through the IPC method
// changes the display name + slug, but the bundle data persists.
func TestRenameDoesNotClobberBundle(t *testing.T) {
	tb := mintTestBundle(t, true, "")
	d, _ := newProfilesDaemon(t, tb.roots, mode.Combined)
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{Name: "first-name", Mode: string(mode.Combined), BundleBytes: tb.bytes, SetActive: true}); err != nil {
		t.Fatalf("AddProfile: %v", err)
	}
	reply, err := d.RenameProfile(ctx, ipc.RenameProfileRequest{Slug: "first-name", NewName: "Second Name"})
	if err != nil {
		t.Fatalf("RenameProfile: %v", err)
	}
	if reply.Profile.Slug != "second-name" {
		t.Errorf("Rename slug = %q, want second-name", reply.Profile.Slug)
	}
	getReply, _ := d.GetActiveProfile(ctx)
	if getReply.Active.Slug != "second-name" {
		t.Errorf("active after rename = %q, want second-name", getReply.Active.Slug)
	}
	if d.currentBundle == nil || d.currentBundle.DeviceID == "" {
		t.Error("rename wiped currentBundle")
	}
}

func mintExpiredTestBundleWithRoots(t *testing.T, roots *bundle.TrustRoots) testBundle {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa generate: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	b := &bundle.EnrollmentBundle{
		Version:            bundle.Version,
		DeviceID:           "expired-device",
		PeerPubkey:         repeatByte('p', 32),
		ACLGroups:          []string{"test"},
		Site:               "expired-lab",
		IssuedAt:           now.Add(-48 * time.Hour),
		ActivationDeadline: now.Add(-24 * time.Hour),
		ExpiresAt:          now.Add(-1 * time.Hour),
		Nonce:              repeatByte('e', 16),
		CAID:               "test-ca",
		CPDevicePubkey:     repeatByte('u', 32),
		CPDevicePrivkey:    repeatByte('v', 32),
		CPDeviceAddress:    "198.18.0.42/24",
		KnownEndpoints: []bundle.KnownEndpoint{{
			Addr:     "127.0.0.1:51820",
			Pubkey:   repeatByte('r', 32),
			Kind:     bundle.KindRelay,
			MeshAddr: "198.18.0.10",
		}},
		InnerMeshSetup: bundle.InnerMeshSetup{
			ManagementURL: "http://mgmt.example.invalid",
			SetupKey:      "11111111-1111-1111-1111-111111111111",
		},
	}
	payload, err := b.Signable()
	if err != nil {
		t.Fatalf("signable: %v", err)
	}
	digest := sha256.Sum256(payload)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	b.Signature = sig
	wire, err := b.Marshal()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if roots == nil {
		roots, err = bundle.NewTrustRoots(&priv.PublicKey)
		if err != nil {
			t.Fatalf("trust roots: %v", err)
		}
	} else if err := roots.Add(&priv.PublicKey); err != nil {
		t.Fatalf("trust roots add: %v", err)
	}
	return testBundle{parsed: b, bytes: wire, roots: roots}
}

func TestLoadPersistedBundleRejectsExpiredLegacyMigration(t *testing.T) {
	exp := mintExpiredTestBundleWithRoots(t, nil)
	ft := newFakeTunnel()
	dir := t.TempDir()
	bundlePath := filepath.Join(dir, "bundle.cbor")
	if err := os.WriteFile(bundlePath, exp.bytes, 0o600); err != nil {
		t.Fatalf("write legacy bundle: %v", err)
	}
	d, err := New(Config{
		BundlePath:        bundlePath,
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        exp.roots,
		InitialMode:       mode.Combined,
		InnerMeshFactory:  func() innermesh.Mesh { return innermesh.NewFake() },
		TunnelFactory:     func() TunnelManager { return ft },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := d.LoadPersistedBundle(); err != nil {
		t.Fatalf("LoadPersistedBundle: %v", err)
	}
	ctx := context.Background()
	st, err := d.GetStatus(ctx)
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if st.BundleLoaded {
		t.Error("expired legacy bundle must not be loaded/activated")
	}
	if err := d.Connect(ctx); err == nil {
		t.Error("Connect succeeded after rejected expired legacy bundle")
	}
	if ft.connectCalls != 0 {
		t.Errorf("tunnel.Connect called %d times, want 0", ft.connectCalls)
	}
}

func TestConnectRejectsExpiredActiveBundle(t *testing.T) {
	valid := mintTestBundle(t, true, "http://mgmt.example.invalid")
	exp := mintExpiredTestBundleWithRoots(t, valid.roots)
	ft := newFakeTunnel()
	dir := t.TempDir()
	d, err := New(Config{
		BundlePath:        filepath.Join(dir, "bundle.cbor"),
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        valid.roots,
		InitialMode:       mode.Combined,
		InnerMeshFactory:  func() innermesh.Mesh { return innermesh.NewFake() },
		TunnelFactory:     func() TunnelManager { return ft },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.Combined),
		BundleBytes: valid.bytes,
	}); err != nil {
		t.Fatalf("AddProfile: %v", err)
	}
	if _, err := d.store.SetActive("alpha"); err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	// Simulate the stored bundle expiring on disk before the next daemon restart.
	if err := os.WriteFile(filepath.Join(dir, "profiles", "alpha.cbor"), exp.bytes, 0o600); err != nil {
		t.Fatalf("overwrite expired bundle: %v", err)
	}
	if err := d.LoadPersistedBundle(); err != nil {
		t.Fatalf("LoadPersistedBundle: %v", err)
	}
	if err := d.Connect(ctx); !errors.Is(err, bundle.ErrExpired) {
		t.Fatalf("Connect(expired) err = %v, want bundle.ErrExpired", err)
	}
	if ft.connectCalls != 0 {
		t.Errorf("tunnel.Connect called %d times on expired bundle, want 0", ft.connectCalls)
	}
}

func TestSetActiveProfileRejectsExpiredAndAllowsInactiveRenewal(t *testing.T) {
	tb1 := mintTestBundle(t, true, "http://mgmt1.example.invalid")
	tb2 := mintTestBundleWithRoots(t, true, "http://mgmt2.example.invalid", tb1.roots)
	exp := mintExpiredTestBundleWithRoots(t, tb1.roots)
	fresh := mintTestBundleWithRoots(t, true, "http://mgmt2-renewed.example.invalid", tb1.roots)

	d, dir := newProfilesDaemon(t, tb1.roots, mode.Combined)
	ctx := context.Background()

	// Seed two profiles: alpha (active) and beta (inactive, netbird-only).
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.Combined),
		BundleBytes: tb1.bytes,
		SetActive:   true,
	}); err != nil {
		t.Fatalf("AddProfile alpha: %v", err)
	}
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "beta",
		Mode:        string(mode.NetbirdOnly),
		BundleBytes: tb2.bytes,
	}); err != nil {
		t.Fatalf("AddProfile beta: %v", err)
	}

	// Simulate beta expiring while inactive.
	if err := os.WriteFile(filepath.Join(dir, "profiles", "beta.cbor"), exp.bytes, 0o600); err != nil {
		t.Fatalf("expire beta on disk: %v", err)
	}

	// Switching to expired beta must fail without disrupting alpha.
	if _, err := d.SetActiveProfile(ctx, ipc.SetActiveProfileRequest{Slug: "beta"}); !errors.Is(err, bundle.ErrExpired) {
		t.Fatalf("SetActiveProfile(expired beta) err = %v, want bundle.ErrExpired", err)
	}
	active, err := d.GetActiveProfile(ctx)
	if err != nil {
		t.Fatalf("GetActiveProfile: %v", err)
	}
	if active.Active.Slug != "alpha" {
		t.Errorf("active profile changed after rejected switch: got %q, want alpha", active.Active.Slug)
	}

	// Renew inactive beta with a fresh bundle without activating it (and with
	// empty Mode to confirm its stored netbird-only mode is preserved).
	replaced, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "beta",
		BundleBytes: fresh.bytes,
		Replace:     true,
		SetActive:   false,
	})
	if err != nil {
		t.Fatalf("AddProfile(replace inactive beta): %v", err)
	}
	if replaced.Profile.Active {
		t.Error("replacing inactive profile must not activate it")
	}
	if replaced.Profile.Mode != string(mode.NetbirdOnly) {
		t.Errorf("replaced inactive profile mode = %q, want netbird-only", replaced.Profile.Mode)
	}
	activeAfterReplace, _ := d.GetActiveProfile(ctx)
	if activeAfterReplace.Active.Slug != "alpha" {
		t.Errorf("active profile = %q after inactive replace, want alpha", activeAfterReplace.Active.Slug)
	}

	// Now switching to renewed beta succeeds.
	switched, err := d.SetActiveProfile(ctx, ipc.SetActiveProfileRequest{Slug: "beta"})
	if err != nil {
		t.Fatalf("SetActiveProfile(renewed beta): %v", err)
	}
	if switched.PreviousActive != "alpha" || switched.Active.Slug != "beta" || !switched.Active.Active {
		t.Errorf("switched = %+v, want prev=alpha active=beta", switched)
	}
}

func TestReplaceActiveProfileUpdatesInMemoryBundle(t *testing.T) {
	tb1 := mintTestBundle(t, true, "http://mgmt1.example.invalid")
	exp := mintExpiredTestBundleWithRoots(t, tb1.roots)
	fresh := mintTestBundleWithRoots(t, true, "http://mgmt1-renewed.example.invalid", tb1.roots)

	d, dir := newProfilesDaemon(t, tb1.roots, mode.WGCP0Only)
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.WGCP0Only),
		BundleBytes: tb1.bytes,
		SetActive:   true,
	}); err != nil {
		t.Fatalf("AddProfile alpha: %v", err)
	}
	// Simulate alpha expiring on disk and being adopted at startup.
	if err := os.WriteFile(filepath.Join(dir, "profiles", "alpha.cbor"), exp.bytes, 0o600); err != nil {
		t.Fatalf("expire alpha: %v", err)
	}
	if err := d.LoadPersistedBundle(); err != nil {
		t.Fatalf("LoadPersistedBundle: %v", err)
	}
	if err := d.Connect(ctx); !errors.Is(err, bundle.ErrExpired) {
		t.Fatalf("Connect before renewal err = %v, want bundle.ErrExpired", err)
	}
	// Replace active alpha in place via AddProfile{Replace: true, SetActive: false}.
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.WGCP0Only),
		BundleBytes: fresh.bytes,
		Replace:     true,
		SetActive:   false,
	}); err != nil {
		t.Fatalf("AddProfile(replace active alpha): %v", err)
	}
	if err := d.Connect(ctx); err != nil {
		t.Fatalf("Connect after active renewal: %v", err)
	}
}

func TestReplaceActiveProfileLeavesRunningTunnelUntilReconnect(t *testing.T) {
	a := mintTestBundle(t, true, "http://a.example.invalid")
	b := mintTestBundleWithRoots(t, true, "http://b.example.invalid", a.roots)
	ft := newFakeTunnel()
	dir := t.TempDir()
	d, err := New(Config{
		BundlePath:        filepath.Join(dir, "bundle.cbor"),
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        a.roots,
		InitialMode:       mode.WGCP0Only,
		InnerMeshFactory:  func() innermesh.Mesh { return innermesh.NewFake() },
		TunnelFactory:     func() TunnelManager { return ft },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.WGCP0Only),
		BundleBytes: a.bytes,
		SetActive:   true,
	}); err != nil {
		t.Fatalf("AddProfile alpha: %v", err)
	}
	if st := ft.State(); st != tunnel.StateUp {
		t.Fatalf("tunnel state = %v, want %v", st, tunnel.StateUp)
	}
	beforeConfigure := ft.configureCalls

	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.WGCP0Only),
		BundleBytes: b.bytes,
		Replace:     true,
		SetActive:   false,
	}); err != nil {
		t.Fatalf("AddProfile(replace active alpha): %v", err)
	}
	if ft.configureCalls != beforeConfigure {
		t.Fatalf("tunnel.Configure called %d times during replace, want %d (running tunnel must not be reconfigured)", ft.configureCalls, beforeConfigure)
	}
	if d.currentBundle == nil || d.currentBundle.InnerMeshSetup.ManagementURL != b.parsed.InnerMeshSetup.ManagementURL {
		t.Fatalf("currentBundle ManagementURL = %v, want %q", d.currentBundle, b.parsed.InnerMeshSetup.ManagementURL)
	}

	if err := d.Connect(ctx); err != nil {
		t.Fatalf("Connect after replace: %v", err)
	}
	if ft.configureCalls <= beforeConfigure {
		t.Fatalf("tunnel.Configure calls after Connect = %d, want > %d", ft.configureCalls, beforeConfigure)
	}
}

func TestSetModeSkipsBringUpOnExpiredActiveBundle(t *testing.T) {
	valid := mintTestBundle(t, true, "http://mgmt.example.invalid")
	exp := mintExpiredTestBundleWithRoots(t, valid.roots)
	ft := newFakeTunnel()
	dir := t.TempDir()
	var createdMesh innermesh.Mesh
	d, err := New(Config{
		BundlePath:        filepath.Join(dir, "bundle.cbor"),
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        valid.roots,
		InitialMode:       mode.WGCP0Only,
		InnerMeshFactory: func() innermesh.Mesh {
			m := innermesh.NewFake()
			createdMesh = m
			return m
		},
		TunnelFactory: func() TunnelManager { return ft },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.WGCP0Only),
		BundleBytes: valid.bytes,
	}); err != nil {
		t.Fatalf("AddProfile: %v", err)
	}
	if _, err := d.store.SetActive("alpha"); err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "profiles", "alpha.cbor"), exp.bytes, 0o600); err != nil {
		t.Fatalf("overwrite expired bundle: %v", err)
	}
	if err := d.LoadPersistedBundle(); err != nil {
		t.Fatalf("LoadPersistedBundle: %v", err)
	}

	if _, err := d.SetMode(ctx, ipc.SetModeRequest{Mode: string(mode.Combined)}); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if ft.connectCalls != 0 {
		t.Errorf("tunnel.Connect called %d times on expired bundle, want 0", ft.connectCalls)
	}
	if createdMesh == nil {
		t.Fatal("expected mesh instance to be constructed on transition to combined")
	}
	if st := createdMesh.State(); st != innermesh.StateClosed {
		t.Errorf("mesh state = %v after SetMode with expired bundle, want closed", st)
	}
	status, err := d.GetStatus(ctx)
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if status.State == ipc.WireStateConnected {
		t.Errorf("daemon status.State = %q, want not connected", status.State)
	}
	if status.InnerMesh != nil && status.InnerMesh.State == ipc.WireStateConnected {
		t.Errorf("daemon InnerMesh.State = %q, want not connected", status.InnerMesh.State)
	}
}

// trackingMesh mirrors Netbird's Configure/Disconnect semantics:
// Configure rejects empty ManagementURL/SetupKey without overwriting
// the prior config, Disconnect retains the stored config, and every
// Connect records which ManagementURL it attempted.
type trackingMesh struct {
	mu           sync.Mutex
	inner        *innermesh.Fake
	cfg          innermesh.Config
	configureErr error
	onConfigure  func(innermesh.Config)
	connectURLs  []string
}

func newTrackingMesh() *trackingMesh {
	return &trackingMesh{inner: innermesh.NewFake()}
}

func (m *trackingMesh) Configure(cfg innermesh.Config) error {
	m.mu.Lock()
	hook := m.onConfigure
	cfgErr := m.configureErr
	m.mu.Unlock()
	if hook != nil {
		hook(cfg)
	}
	if cfgErr != nil {
		return cfgErr
	}
	if cfg.ManagementURL == "" {
		return errors.New("innermesh/netbird: Config.ManagementURL required")
	}
	if cfg.SetupKey == "" {
		return errors.New("innermesh/netbird: Config.SetupKey required")
	}
	m.mu.Lock()
	m.cfg = cfg
	m.mu.Unlock()
	return m.inner.Configure(cfg)
}

func (m *trackingMesh) Connect(ctx context.Context) error {
	m.mu.Lock()
	url := m.cfg.ManagementURL
	if url == "" {
		m.mu.Unlock()
		return errors.New("innermesh/netbird: not configured")
	}
	m.connectURLs = append(m.connectURLs, url)
	m.mu.Unlock()
	return m.inner.Connect(ctx)
}

func (m *trackingMesh) currentURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.ManagementURL
}

func (m *trackingMesh) urls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.connectURLs))
	copy(out, m.connectURLs)
	return out
}

func (m *trackingMesh) Disconnect(ctx context.Context) error { return m.inner.Disconnect(ctx) }
func (m *trackingMesh) State() innermesh.State               { return m.inner.State() }
func (m *trackingMesh) Stats() (innermesh.Stats, error)      { return m.inner.Stats() }
func (m *trackingMesh) Logs(tail int) []string               { return m.inner.Logs(tail) }
func (m *trackingMesh) Close() error                         { return m.inner.Close() }

func TestReconnectAfterReplaceWithoutInnerMeshDoesNotReuseStaleSettings(t *testing.T) {
	withMesh := mintTestBundle(t, true, "http://old-mgmt.example.invalid")
	withoutMesh := mintTestBundleWithRoots(t, true, "", withMesh.roots)
	ft := newFakeTunnel()
	tm := newTrackingMesh()
	dir := t.TempDir()
	d, err := New(Config{
		BundlePath:        filepath.Join(dir, "bundle.cbor"),
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        withMesh.roots,
		InitialMode:       mode.Combined,
		InnerMeshFactory:  func() innermesh.Mesh { return tm },
		TunnelFactory:     func() TunnelManager { return ft },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.Combined),
		BundleBytes: withMesh.bytes,
		SetActive:   true,
	}); err != nil {
		t.Fatalf("AddProfile alpha: %v", err)
	}
	if len(tm.connectURLs) != 1 || tm.connectURLs[0] != "http://old-mgmt.example.invalid" {
		t.Fatalf("initial mesh connectURLs = %v, want [http://old-mgmt.example.invalid]", tm.connectURLs)
	}

	// Replace active alpha with a valid bundle that carries no inner-mesh setup.
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		BundleBytes: withoutMesh.bytes,
		Replace:     true,
		SetActive:   false,
	}); err != nil {
		t.Fatalf("AddProfile(replace without mesh): %v", err)
	}
	if err := d.Disconnect(ctx); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}

	// Reconnecting must surface the configuration error and never reuse the
	// previous bundle's NetBird settings.
	if err := d.Connect(ctx); !errors.Is(err, innermesh.ErrBundleMissingInnerMeshSetup) {
		t.Fatalf("Connect after replace without mesh err = %v, want ErrBundleMissingInnerMeshSetup", err)
	}
	if len(tm.connectURLs) != 1 {
		t.Fatalf("mesh.Connect called after configure failure: connectURLs = %v, want single initial connect", tm.connectURLs)
	}
	if st := tm.State(); st != innermesh.StateClosed {
		t.Errorf("mesh state = %v, want closed", st)
	}

	// Direct inner-mesh retry must also refuse to reuse the stale settings.
	if err := d.EnableInnerMesh(ctx); !errors.Is(err, innermesh.ErrBundleMissingInnerMeshSetup) {
		t.Fatalf("EnableInnerMesh after replace without mesh err = %v, want ErrBundleMissingInnerMeshSetup", err)
	}
	if len(tm.connectURLs) != 1 {
		t.Fatalf("EnableInnerMesh reused stale mesh settings: connectURLs = %v", tm.connectURLs)
	}

	// Also verify a mesh.Configure error on a bundle that does carry setup
	// skips mesh.Connect and returns the error.
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		BundleBytes: withMesh.bytes,
		Replace:     true,
		SetActive:   false,
	}); err != nil {
		t.Fatalf("AddProfile(restore with mesh): %v", err)
	}
	cfgErr := errors.New("injected configure failure")
	tm.configureErr = cfgErr
	if err := d.Connect(ctx); !errors.Is(err, cfgErr) {
		t.Fatalf("Connect with mesh.Configure failure err = %v, want %v", err, cfgErr)
	}
	if len(tm.connectURLs) != 1 {
		t.Fatalf("mesh.Connect called despite mesh.Configure error: connectURLs = %v", tm.connectURLs)
	}
}

func TestEnableInnerMeshChecksExpiryAndPreservesManualProfile(t *testing.T) {
	valid := mintTestBundle(t, true, "http://bundle-mgmt.example.invalid")
	exp := mintExpiredTestBundleWithRoots(t, valid.roots)
	ft := newFakeTunnel()
	tm := newTrackingMesh()
	dir := t.TempDir()
	d, err := New(Config{
		BundlePath:        filepath.Join(dir, "bundle.cbor"),
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        valid.roots,
		InitialMode:       mode.NetbirdOnly,
		InnerMeshFactory:  func() innermesh.Mesh { return tm },
		TunnelFactory:     func() TunnelManager { return ft },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.NetbirdOnly),
		BundleBytes: valid.bytes,
		SetActive:   true,
	}); err != nil {
		t.Fatalf("AddProfile alpha: %v", err)
	}
	if err := d.DisableInnerMesh(ctx); err != nil {
		t.Fatalf("DisableInnerMesh: %v", err)
	}
	beforeRetry := len(tm.connectURLs)

	// Simulate the active bundle expiring while the mesh is disabled.
	if err := os.WriteFile(filepath.Join(dir, "profiles", "alpha.cbor"), exp.bytes, 0o600); err != nil {
		t.Fatalf("expire alpha: %v", err)
	}
	if err := d.LoadPersistedBundle(); err != nil {
		t.Fatalf("LoadPersistedBundle: %v", err)
	}

	// Bundle-derived inner-mesh retry must fail closed on the expired bundle
	// and surface the error in diagnostics.
	if err := d.EnableInnerMesh(ctx); !errors.Is(err, bundle.ErrExpired) {
		t.Fatalf("EnableInnerMesh(expired bundle) err = %v, want bundle.ErrExpired", err)
	}
	if len(tm.urls()) != beforeRetry {
		t.Fatalf("mesh.Connect called on expired bundle: connectURLs = %v", tm.urls())
	}
	diag, err := d.GetDiagnostics(ctx)
	if err != nil {
		t.Fatalf("GetDiagnostics: %v", err)
	}
	if diag.LastError == "" {
		t.Fatal("expected LastError to be populated after expired-bundle EnableInnerMesh failure")
	}

	// Replacing the expired bundle and retrying EnableInnerMesh must succeed
	// and clear the prior expiry error from diagnostics.
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		BundleBytes: valid.bytes,
		Replace:     true,
		SetActive:   false,
	}); err != nil {
		t.Fatalf("AddProfile(replace valid): %v", err)
	}
	if err := d.EnableInnerMesh(ctx); err != nil {
		t.Fatalf("EnableInnerMesh(after valid replace): %v", err)
	}
	diag, err = d.GetDiagnostics(ctx)
	if err != nil {
		t.Fatalf("GetDiagnostics after recovery: %v", err)
	}
	if diag.LastError != "" {
		t.Fatalf("LastError = %q after EnableInnerMesh recovery, want empty", diag.LastError)
	}

	// Expire again and verify an independently configured mesh profile via
	// SetInnerMeshProfile is still allowed to connect and clears LastError.
	if err := d.DisableInnerMesh(ctx); err != nil {
		t.Fatalf("DisableInnerMesh: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "profiles", "alpha.cbor"), exp.bytes, 0o600); err != nil {
		t.Fatalf("re-expire alpha: %v", err)
	}
	if err := d.LoadPersistedBundle(); err != nil {
		t.Fatalf("LoadPersistedBundle(re-expire): %v", err)
	}
	if err := d.EnableInnerMesh(ctx); !errors.Is(err, bundle.ErrExpired) {
		t.Fatalf("EnableInnerMesh(re-expired) err = %v, want bundle.ErrExpired", err)
	}
	beforeManual := len(tm.urls())
	if err := d.SetInnerMeshProfile(ctx, ipc.SetInnerMeshProfileRequest{
		ManagementURL: "http://manual-mgmt.example.invalid",
		SetupKey:      "manual-setup-key",
	}); err != nil {
		t.Fatalf("SetInnerMeshProfile: %v", err)
	}
	if err := d.EnableInnerMesh(ctx); err != nil {
		t.Fatalf("EnableInnerMesh(manual profile): %v", err)
	}
	urls := tm.urls()
	if len(urls) != beforeManual+1 || urls[len(urls)-1] != "http://manual-mgmt.example.invalid" {
		t.Fatalf("manual profile connectURLs = %v, want trailing http://manual-mgmt.example.invalid", urls)
	}
	diag, err = d.GetDiagnostics(ctx)
	if err != nil {
		t.Fatalf("GetDiagnostics after manual recovery: %v", err)
	}
	if diag.LastError != "" {
		t.Fatalf("LastError = %q after manual EnableInnerMesh recovery, want empty", diag.LastError)
	}
}

func TestSetInnerMeshProfileAndEnableInnerMeshSerializeProvenance(t *testing.T) {
	valid := mintTestBundle(t, true, "http://bundle-mgmt.example.invalid")
	ft := newFakeTunnel()
	tm := newTrackingMesh()
	dir := t.TempDir()
	d, err := New(Config{
		BundlePath:        filepath.Join(dir, "bundle.cbor"),
		ProfilesDir:       filepath.Join(dir, "profiles"),
		ActiveProfilePath: filepath.Join(dir, "active.json"),
		SocketPath:        filepath.Join(dir, "ipc.sock"),
		ConfigPath:        filepath.Join(dir, "config.toml"),
		TrustRoots:        valid.roots,
		InitialMode:       mode.NetbirdOnly,
		InnerMeshFactory:  func() innermesh.Mesh { return tm },
		TunnelFactory:     func() TunnelManager { return ft },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	if _, err := d.AddProfile(ctx, ipc.AddProfileRequest{
		Name:        "alpha",
		Mode:        string(mode.NetbirdOnly),
		BundleBytes: valid.bytes,
		SetActive:   true,
	}); err != nil {
		t.Fatalf("AddProfile alpha: %v", err)
	}
	if err := d.DisableInnerMesh(ctx); err != nil {
		t.Fatalf("DisableInnerMesh: %v", err)
	}

	// Hold SetInnerMeshProfile inside mesh.Configure while a concurrent
	// EnableInnerMesh attempts to run. Serialization must prevent
	// EnableInnerMesh from racing in and overwriting the manual profile or
	// tagging bundle settings as manual.
	enteredManual := make(chan struct{})
	releaseManual := make(chan struct{})
	var once sync.Once
	tm.mu.Lock()
	tm.onConfigure = func(cfg innermesh.Config) {
		if cfg.ManagementURL == "http://manual-mgmt.example.invalid" {
			once.Do(func() {
				close(enteredManual)
				<-releaseManual
			})
		}
	}
	tm.mu.Unlock()

	setErrCh := make(chan error, 1)
	go func() {
		setErrCh <- d.SetInnerMeshProfile(ctx, ipc.SetInnerMeshProfileRequest{
			ManagementURL: "http://manual-mgmt.example.invalid",
			SetupKey:      "manual-setup-key",
		})
	}()

	<-enteredManual
	enableErrCh := make(chan error, 1)
	go func() {
		enableErrCh <- d.EnableInnerMesh(ctx)
	}()

	// Give EnableInnerMesh a brief moment to block on meshCfgMu before
	// releasing SetInnerMeshProfile.
	time.Sleep(25 * time.Millisecond)
	close(releaseManual)

	if err := <-setErrCh; err != nil {
		t.Fatalf("SetInnerMeshProfile: %v", err)
	}
	if err := <-enableErrCh; err != nil {
		t.Fatalf("EnableInnerMesh: %v", err)
	}

	// Mesh configuration and provenance flag must agree.
	d.mu.RLock()
	manual := d.meshProfileManual
	d.mu.RUnlock()
	if !manual {
		t.Fatal("expected meshProfileManual = true after serialized SetInnerMeshProfile")
	}
	if got := tm.currentURL(); got != "http://manual-mgmt.example.invalid" {
		t.Fatalf("mesh cfg URL = %q, want http://manual-mgmt.example.invalid", got)
	}
	urls := tm.urls()
	if len(urls) == 0 || urls[len(urls)-1] != "http://manual-mgmt.example.invalid" {
		t.Fatalf("EnableInnerMesh connected to %v, want trailing http://manual-mgmt.example.invalid", urls)
	}
}
