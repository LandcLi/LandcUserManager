package v1

import (
	"time"

	"github.com/LandcLi/landc-go/frame/pkg/meta"
)

// GetUserInfoRequest 获取用户信息请求。
//
// UserID 的取值优先级：
//  1. 请求里显式指定（服务间调用，例如 LandcSSO 的 OIDC /userinfo 需要按
//     令牌里的 sub 取用户档案，此时没有「当前登录用户」这个概念）；
//  2. 未指定时取 Auth 中间件从 JWT claims 解析并注入的当前用户。
//
// 普通前端调用不要传 user_id —— 那等于把「查谁」的决定权交给客户端。
type GetUserInfoRequest struct {
	meta.Meta `path:"/api/user/get-user-info" method:"POST"`

	// UserID 可选。仅服务间调用使用；0 表示取当前登录用户。
	UserID uint `json:"user_id"`
}

// GetUserInfoResponse 获取用户信息响应
type GetUserInfoResponse struct {
	ID        uint      `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email"`
	Nickname  string    `json:"nickname"`
	Avatar    string    `json:"avatar"`
	Phone     string    `json:"phone"`
	Status    int       `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// PasswordChangedAt 是最近一次改密时刻（零值＝从未改过）。
	//
	// SSO 用它判定「这枚令牌是不是比密码还旧」：令牌的 iat 早于它即拒绝。
	// 这是 D053 那条「改密要踢下线」的实现依据 —— 令牌是无状态快照，
	// 只有拿账号侧的时间戳才比得出来。
	//
	// 这个字段只应在服务间调用里被读（它是安全元数据，不是个人资料）。
	PasswordChangedAt time.Time `json:"password_changed_at"`
}
