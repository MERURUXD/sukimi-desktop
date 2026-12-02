package backend

import "testing"

// Suwayomi 的键就是地址（本机数据以前按地址存，升级后对得上）；别的后端、别的账号各是各的，没查到账号的没有键。
func TestScopeKeys(t *testing.T) {
	suwa := SuwayomiAt("https://example.invalid/")
	if got := (Account{Instance: suwa}).Key(); got != "https://example.invalid" || suwa.Key() != got {
		t.Errorf("Suwayomi 的键应是去掉末尾斜杠的地址：%q、%q", suwa.Key(), got)
	}
	shiki := Instance{Kind: Shiki, ID: "https://example.invalid"}
	keys := map[string]Account{}
	for _, a := range []Account{{Instance: suwa}, {Instance: shiki, User: 1}, {Instance: shiki, User: 2}, {Instance: Instance{Kind: Shiki, ID: "other"}, User: 1}} {
		k := a.Key()
		if prev, ok := keys[k]; ok || k == "" {
			t.Errorf("%+v 的键 %q 与 %+v 重了或为空", a, k, prev)
		}
		keys[k] = a
	}
	for _, a := range []Account{{}, {Instance: shiki}, {Instance: shiki, User: -1}, {Instance: Instance{Kind: Shiki}, User: 1}} {
		if a.Resolved() || a.Key() != "" {
			t.Errorf("%+v 不该算查到了账号", a)
		}
	}
}
