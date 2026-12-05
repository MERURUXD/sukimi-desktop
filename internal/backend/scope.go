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
// 查到了账号（Known）才算数，查不到的这次连接不开私有数据，不拿别人的顶。
//
// Suwayomi 旧版没有账号查询，同网页版当作单用户 0；它的键就是地址，与升级前按地址存的本机数据对得上。
// 升级前按地址存的离线副本由第一个查到的真实账号认领（offline.Open）。
type Account struct {
	Instance
	User  int  `json:"user,omitempty"`
	Known bool `json:"known,omitempty"`
}

// AccountOf 是查到的账号。
func AccountOf(server Instance, user int) Account {
	return Account{Instance: server, User: user, Known: true}
}

func (a Account) Resolved() bool {
	return a.Known && a.User >= 0 && a.Instance.Key() != ""
}

// Key 是这个账号在本机的名字，没查到账号时为空。
func (a Account) Key() string {
	switch {
	case !a.Resolved():
		return ""
	case a.Kind == Suwayomi && a.User == 0:
		return a.Instance.Key()
	}
	return a.Instance.Key() + "\n" + strconv.Itoa(a.User)
}

// Unclaimed 是升级前 Suwayomi 按地址存、不分账号的本机数据的归属，键与单用户 0 相同。
func (i Instance) Unclaimed() Account {
	return AccountOf(i, 0)
}

// DirName 把 Key 摘成目录名。key 为空时也给出名字，调用方先判空。
func DirName(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}
