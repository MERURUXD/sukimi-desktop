package backend

import (
	"context"
	"errors"
	"time"
)

// Accounts 是服务端上的账号（Shiki）：首次初始化、改自己的密码，管理员管别的账号。
// Conn 不一定实现，界面用类型断言取。密码只在这次请求里用，不保存、不进日志与错误信息。
type Accounts interface {
	// Setup 在还没有账号的服务端上建第一个管理员并登录。token 是服务端数据目录里 setup-token 文件的内容，
	// 不对时报 ErrForbidden（见 ServerError）。
	Setup(ctx context.Context, token, name, password string) error
	// ChangePassword 改当前账号的密码，当前密码不对报 ErrBadLogin。成功后这个账号在所有设备上的登录
	// 都作废，这台也要重新登录（本机令牌已删）。
	ChangePassword(ctx context.Context, current, next string) error
	// 以下仅管理员。重置密码与删账号都会让那个账号的登录作废；不能删自己。
	Users(ctx context.Context) ([]User, error)
	// CreateUser 的名字已被占用时报 ErrNameTaken。
	CreateUser(ctx context.Context, name, password string, admin bool) (User, error)
	DeleteUser(ctx context.Context, id int) error
	ResetPassword(ctx context.Context, id int, password string) error
}

type User struct {
	ID      int
	Name    string
	Admin   bool
	Created time.Time
}

// MinPasswordLen 是 Shiki 认的最短密码（按字节数）。
const MinPasswordLen = 8

var ErrNameTaken = errors.New("这个名字已有账号")
