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
		t.Errorf("Suwayomi 单用户 0 的键应是去掉末尾斜杠的地址：%q、%q", suwa.Key(), got)
	}
	shiki := Instance{Kind: Shiki, ID: "https://example.invalid"}
	keys := map[string]Account{}
	for _, a := range []Account{AccountOf(suwa, 0), AccountOf(suwa, 1), AccountOf(suwa, 2), AccountOf(shiki, 1), AccountOf(shiki, 2), AccountOf(Instance{Kind: Shiki, ID: "other"}, 1)} {
		k := a.Key()
		if prev, ok := keys[k]; ok || k == "" {
			t.Errorf("%+v 的键 %q 与 %+v 重了或为空", a, k, prev)
		}
		keys[k] = a
	}
	for _, a := range []Account{{}, {Instance: suwa}, {Instance: shiki}, {Instance: shiki, User: 1}, AccountOf(shiki, -1), AccountOf(Instance{Kind: Shiki}, 1)} {
		if a.Resolved() || a.Key() != "" {
			t.Errorf("%+v 不该算查到了账号", a)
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
			t.Errorf("%s 读回 %+v，应为 %+v（%v）", b, got, want, err)
		}
	}
}
