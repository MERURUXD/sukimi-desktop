package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// Instance 是一台服务端：后端种类加它的实例 ID。本机按它分开公共数据（封面、页图、超分缓存）。
// 同一地址换了后端或重装了服务端，作品与章节的编号就对不上了，不能共用。
type Instance struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id"`
}

// SuwayomiAt 是地址 addr 上的 Suwayomi。Suwayomi 没有实例 ID，用地址代替：换了地址就当另一台。
func SuwayomiAt(addr string) Instance {
	return Instance{Kind: Suwayomi, ID: strings.TrimRight(addr, "/")}
}

// Key 是这台服务端在本机的名字，空表示不知道是哪台。
// Suwayomi 的就是地址：与以前按地址分开存的本机数据对得上，升级后不用搬。
func (i Instance) Key() string {
	switch {
	case i.Kind == "" || i.ID == "":
		return ""
	case i.Kind == Suwayomi:
		return i.ID
	}
	return string(i.Kind) + "\n" + i.ID
}

// Account 是一台服务端上的一个账号：本机按它分开私有数据（离线副本与待回传进度、快照、Bangumi 对照）。
//
// Suwayomi 的本机数据一直按地址存，不分账号（User 不用）；其余后端要查到账号（User > 0）才算数，
// 查不到的这次连接不开私有数据，不拿别人的顶。
type Account struct {
	Instance
	User int `json:"user,omitempty"`
}

func (a Account) Resolved() bool {
	return a.Instance.Key() != "" && (a.Kind == Suwayomi || a.User > 0)
}

// Key 是这个账号在本机的名字，没查到账号时为空。
func (a Account) Key() string {
	switch {
	case !a.Resolved():
		return ""
	case a.Kind == Suwayomi:
		return a.Instance.Key()
	}
	return a.Instance.Key() + "\n" + strconv.Itoa(a.User)
}

// DirName 把 Key 摘成目录名。key 为空时也给出名字，调用方先判空。
func DirName(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}
