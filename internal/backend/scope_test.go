package backend

import (
	"encoding/json"
	"testing"
)

// Accounts have separate keys. Legacy single-user Suwayomi uses account zero and the address-only key for local data compatibility.
// An unidentified account gets no key.
func TestScopeKeys(t *testing.T) {
	suwa := SuwayomiAt("https://example.invalid/")
	if got := suwa.Unclaimed().Key(); got != "https://example.invalid" || suwa.Key() != got {
		t.Errorf("The key for Suwayomi single-user account 0 should be the address without a trailing slash: %q, %q", suwa.Key(), got)
	}
	shiki := Instance{Kind: Shiki, ID: "https://example.invalid"}
	keys := map[string]Account{}
	for _, a := range []Account{AccountOf(suwa, 0), AccountOf(suwa, 1), AccountOf(suwa, 2), AccountOf(shiki, 1), AccountOf(shiki, 2), AccountOf(Instance{Kind: Shiki, ID: "other"}, 1)} {
		k := a.Key()
		if prev, ok := keys[k]; ok || k == "" {
			t.Errorf("Scope %+v has key %q that is empty or duplicates the key for %+v", a, k, prev)
		}
		keys[k] = a
	}
	for _, a := range []Account{{}, {Instance: suwa}, {Instance: shiki}, {Instance: shiki, User: 1}, AccountOf(shiki, -1), AccountOf(Instance{Kind: Shiki}, 1)} {
		if a.Resolved() || a.Key() != "" {
			t.Errorf("%+v should not count as an account lookup success", a)
		}
	}
}

// After a config round trip, account zero remains known; a server-only record still has no known account.
func TestAccountJSONRoundTrip(t *testing.T) {
	suwa := SuwayomiAt("https://example.invalid")
	for _, want := range []Account{AccountOf(suwa, 0), AccountOf(suwa, 3), {Instance: suwa}} {
		b, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		var got Account
		if err := json.Unmarshal(b, &got); err != nil || got != want {
			t.Errorf("%s decoded to %+v, want %+v (%v)", b, got, want, err)
		}
	}
}
