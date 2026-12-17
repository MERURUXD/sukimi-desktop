package backend

import (
	"encoding/json"
	"testing"
)

// 账号各是各的键；Suwayomi 单用户 0（旧版没有账号查询）的键就是地址，与升级前按地址存的本机数据对得上。
// 没查到账号的没有键。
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

// 存进配置再读回来，单用户 0 仍算查到；只有服务端那一半的仍算没查到。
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
