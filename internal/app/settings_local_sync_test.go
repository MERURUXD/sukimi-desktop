package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
)

type fictionalSync struct {
	calls chan connect.SyncYomiConfig
}

func (*fictionalSync) PreviewSyncYomi(context.Context) (connect.SyncYomiCoverage, error) {
	return connect.SyncYomiCoverage{Manga: 4, Skipped: 2, Categories: 3}, nil
}

func (f *fictionalSync) SyncYomi(ctx context.Context, c connect.SyncYomiConfig, progress func(string)) error {
	f.calls <- c
	switch len(f.calls) {
	case 1:
		return fmt.Errorf("first use: %w", connect.ErrSyncYomiConsent)
	case 2:
		return nil
	}
	progress("merge")
	<-ctx.Done()
	return ctx.Err()
}

func TestLocalSyncManualConsentAndCancel(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.keys = &backend.MemoryKeyring{}
	h.a.dial = connect.NewDialer(t.TempDir())
	t.Cleanup(func() { stopLocal(h.a.dial) })
	act(func() {})()
	h.tt.Frame()
	h.click(zh.AuthRunLocal())
	h.until("embedded library", func() bool { return h.a.screen == screenMain && !h.a.busy })
	if !h.a.hasLocalSync() {
		t.Fatal("missing embedded sync")
	}
	openSettingsTab(h, "sync")
	wait := func(label string) { t.Helper(); h.until(label, func() bool { return h.tt.HasText(label) }) }
	wait(zh.SettingsSyncYomiSave())
	s := h.a.localSync
	f := &fictionalSync{calls: make(chan connect.SyncYomiConfig, 4)}
	s.host, h.a.syncAuto.host = f, f
	const addr = "https://fictional.invalid/library"
	h.typeInto(zh.SettingsSyncServerAddress(), addr)
	h.typeInto(zh.SettingsSyncAPIKey(), "fictional")
	h.click(zh.SettingsSyncYomiSave())
	wait(zh.SettingsSyncNever())
	clickControl(h, zh.SettingsSyncNow())
	wait(zh.SettingsSyncYomiConsent("fictional.invalid"))
	wait(zh.SettingsSyncYomiCoverage(4, 2, 3))
	if len(f.calls) != 1 {
		t.Fatal("coverage contacted sync host")
	}
	h.click(zh.SettingsSyncYomiConfirm())
	h.until("consent cleared", func() bool { return s.phase == syncReady && !h.tt.HasText(zh.SettingsSyncYomiConfirm()) })
	if h.tt.HasText(zh.SettingsSyncNever()) {
		t.Fatal("missing last success")
	}
	clickControl(h, zh.SettingsSyncNow())
	wait(zh.SettingsSyncMerging())
	clickControl(h, zh.CommonCancel())
	wait(zh.SettingsSyncYomiCanceled())
	if len(f.calls) != 3 {
		t.Fatal("unexpected sync count")
	}
	for _, confirm := range []bool{false, true, false} {
		c := <-f.calls
		if c.Confirm != confirm || c.URL != addr || c.Token != "fictional" {
			t.Fatal("wrong destination or consent")
		}
	}
	h.click(zh.SettingsSyncYomiForget())
	wait(zh.SettingsSyncYomiSave())
	if _, err := s.store.Load(); err != backend.ErrNoToken {
		t.Fatal("credential retained")
	}
}

func TestLocalSyncAddress(t *testing.T) {
	for _, addr := range []string{"http://fictional.invalid", "https://user@fictional.invalid", "https://fictional.invalid/?key", "https://fictional.invalid/#fragment", "https://fictional.invalid:65536"} {
		if (syncConnection{URL: addr, Token: "fictional"}).valid() {
			t.Fatal("unsafe destination accepted")
		}
	}
}

func TestLocalSyncEmbeddedPreviewAndConsent(t *testing.T) {
	d := connect.NewDialer(t.TempDir())
	if _, err := d.Probe(t.Context(), connect.LocalAddr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopLocal(d) })
	host := d.LocalSync()
	if _, err := host.PreviewSyncYomi(t.Context()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request before consent")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	cfg := connect.SyncYomiConfig{URL: server.URL, Token: "fictional"}
	if !errors.Is(host.SyncYomi(t.Context(), cfg, nil), connect.ErrSyncYomiConsent) {
		t.Fatal("missing first-use consent gate")
	}
}

func TestLocalSyncCredentialScope(t *testing.T) {
	keys := &backend.MemoryKeyring{}
	instance := backend.Instance{Kind: backend.Shiki, ID: "fictional"}
	owner := backend.AccountOf(instance, 1)
	if err := syncSlot(keys, owner).Save("fictional"); err != nil {
		t.Fatal(err)
	}
	other := backend.Instance{Kind: backend.Shiki, ID: "other"}
	for _, slot := range []backend.TokenStore{syncSlot(keys, backend.AccountOf(instance, 2)), syncSlot(keys, backend.AccountOf(other, 1)), keys.For(connect.LocalAddr, instance)} {
		if _, err := slot.Load(); !errors.Is(err, backend.ErrNoToken) {
			t.Fatal("credential leaked across scopes")
		}
	}
}
