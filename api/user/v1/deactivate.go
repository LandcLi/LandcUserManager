package v1

import "github.com/LandcLi/landc-go/frame/pkg/meta"

// DeactivateRequest 注销（自我删除）请求。
//
// 要密码不要短信/邮箱验证码：注销是**不可逆**的，一张被别人拿到的令牌不该
// 足以毁掉账号；而验证码依赖外部通道（SMTP/短信），通道一坏就没人能注销自己。
// 密码是唯一「只有本人知道」的东西。
//
// UserID 不从请求体取，由 Auth 中间件从 JWT claims 注入（防 IDOR）。
type DeactivateRequest struct {
	meta.Meta `path:"/api/user/deactivate" method:"POST"`
	Password  string `json:"password" binding:"required,min=6,max=50"`
}

// DeactivateResponse 注销响应。
//
// 不回任何用户字段：注销之后那些字段已经不存在了，回显等于自证没删干净。
type DeactivateResponse struct {
	Success bool `json:"success"`
}
