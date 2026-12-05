package middleware

import (
	"context"
	"crypto/subtle"
	"strings"
	"time"

	frameauth "github.com/LandcLi/landc-go/frame/pkg/auth"
	"github.com/LandcLi/landc-go/frame/pkg/response"
	"github.com/gin-gonic/gin"

	"github.com/LandcLi/LandcUserManager/dao"
	"github.com/LandcLi/LandcUserManager/utility/config"
)

// ctxKey 用于在 request context 中传递鉴权信息。
// 注意：landc-go createHandler 传给 controller 的是 c.Request.Context()（标准 Go context），
// 因此鉴权信息必须注入 request context，而非仅存 gin.Context keys。
type ctxKey string

const (
	userIDKey   ctxKey = "auth.user_id"
	usernameKey ctxKey = "auth.username"
	scopeKey    ctxKey = "auth.scope"
	clientIDKey ctxKey = "auth.client_id"
)

// UserIDFromContext 从 request context 读取当前登录用户 ID（由 Auth 中间件注入）。
func UserIDFromContext(ctx context.Context) (uint, bool) {
	v, ok := ctx.Value(userIDKey).(uint)
	return v, ok
}

// UsernameFromContext 从 request context 读取当前登录用户名。
func UsernameFromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(usernameKey).(string)
	return v, ok
}

// publicPaths 无需鉴权的公开路径
var publicPaths = map[string]bool{
	"/api/user/login":              true,
	"/api/user/register":           true,
	"/api/user/reset-password":     true,
	"/api/common/send-verify-code": true,
	// 健康检查端点
	"/health": true,
	"/ready":  true,
}

// ServiceKeyHeader 服务间调用凭证的请求头名。
const ServiceKeyHeader = "X-Service-Key"

// accountStatusActive 与 model.User.Status 同一套取值：1=活跃。
// 只把 1 当可用是刻意的 —— 将来新增状态（3=冻结）时默认落到拒绝那一边，
// 而不是因为「没在这个判断里」被静默放行。
const accountStatusActive = 1

// tokenIssuedBefore 判断「这枚令牌是不是比密码还旧」。
//
// 判定依据是 iat 与 password_changed_at 的比较，两边都截断到秒：
// JWT 的 iat 只有秒精度，而改密时刻带纳秒。不截断会出现「改密后同一秒内
// 重新登录拿到的新令牌也被判成旧令牌」—— 症状是「改完密码就登不进去了（有时）」，
// 这是最难复现、也最难归因的一类 bug。
//
// 同一秒内签发的令牌会通过（窗口 ≤ 1 秒）。这是精度限制换来的，
// 不是语义放水：真正的攻击面是「改密前几分钟/几小时签发的令牌」。
func tokenIssuedBefore(passwordChangedAt, issuedAt time.Time) bool {
	if passwordChangedAt.IsZero() || issuedAt.IsZero() {
		return false
	}
	return issuedAt.Truncate(time.Second).Before(passwordChangedAt.Truncate(time.Second))
}

// isServiceCall 判断请求是否来自可信的内部服务。
//
// 用途：LandcSSO 的 OIDC /userinfo 要按令牌里的 sub 读取用户档案，这是服务间调用，
// 手上没有「当前登录用户」的 token。共享密钥给这条路留口子，外部客户端无法伪造。
//
// 未配置密钥（cfg.ServiceAuth.Key == ""）时恒为 false —— 漏配只会更严格，不会放开。
func isServiceCall(c *gin.Context) bool {
	cfg := config.TryGetConfig()
	if cfg == nil || cfg.ServiceAuth.Key == "" {
		return false
	}
	got := c.GetHeader(ServiceKeyHeader)
	if got == "" {
		return false
	}
	// 恒定时间比较，避免通过响应耗时逐字节猜密钥
	return subtle.ConstantTimeCompare([]byte(got), []byte(cfg.ServiceAuth.Key)) == 1
}

// Auth returns a Gin middleware that validates Bearer tokens using framework JWT.
// 公开路径（登录/注册/重置密码/发送验证码）直接放行，其余路径要求携带有效 token，
// 并将解析出的 claims 注入 request context 与 gin.Context，供控制器从 token 取值（防止 IDOR）。
//
// 服务间调用（携带正确的 X-Service-Key）也放行，用于 SSO 按 user_id 反查用户档案。
// 这类请求没有用户身份，因此不注入 user_id —— 控制器必须显式使用请求体里的 user_id。
func Auth() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 公开路径放行
		if publicPaths[c.Request.URL.Path] {
			c.Next()
			return
		}

		// 服务间调用放行（不注入用户身份）
		if isServiceCall(c) {
			c.Next()
			return
		}

		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			response.Unauthorized(c, "missing authorization header")
			c.Abort()
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
			response.Unauthorized(c, "invalid authorization header format")
			c.Abort()
			return
		}

		token := parts[1]

		claims, err := frameauth.ParseToken(token)
		if err != nil {
			response.Unauthorized(c, "invalid or expired token")
			c.Abort()
			return
		}

		// 注入 request context（createHandler 传 c.Request.Context() 给 controller）
		reqCtx := c.Request.Context()

		// 账号状态与改密时间戳的实时回查（D053）。
		//
		// 为什么必须回查：JWT 是**签发那一刻的快照**，签名有效不代表仍然可用。
		// 此前这里只验签名与过期，于是：
		//   - 注销（Status=2）/ 被禁用（Status=0）之后，旧令牌能一直用到过期；
		//   - 改密之后，旧令牌同样照旧 —— 「改密把别人踢下线」这个默认预期落空。
		// 实测过（archive/account-loop-2026-12-05）：改密后 introspect 仍是 active。
		//
		// 代价是每条鉴权一次主键查询。本服务就是账号库本身、且 FindByID 走缓存，
		// 这个代价可以接受；换成「缓存里放 N 分钟」则会把「立刻失效」变成
		// 「最多 N 分钟后失效」—— 而用户最不能接受的就是「我明明注销了，它还能用」。
		//
		// 失败关闭：查不到（DB 错/用户不存在）一律拒绝。放行一个「可能已注销」
		// 的账号，等于把安全性交给可用性。
		user, lookupErr := dao.GetUserDao().FindByID(reqCtx, claims.UserID)
		if lookupErr != nil || user == nil {
			response.Unauthorized(c, "account not found or unavailable")
			c.Abort()
			return
		}
		if user.Status != accountStatusActive {
			response.Unauthorized(c, "account is disabled or deactivated")
			c.Abort()
			return
		}
		if claims.IssuedAt != nil && tokenIssuedBefore(user.PasswordChangedAt, claims.IssuedAt.Time) {
			response.Unauthorized(c, "password changed, please sign in again")
			c.Abort()
			return
		}

		reqCtx = context.WithValue(reqCtx, userIDKey, claims.UserID)
		reqCtx = context.WithValue(reqCtx, usernameKey, claims.Username)
		reqCtx = context.WithValue(reqCtx, scopeKey, claims.Scope)
		reqCtx = context.WithValue(reqCtx, clientIDKey, claims.ClientID)
		c.Request = c.Request.WithContext(reqCtx)

		// 保留 gin.Context keys（兼容 gin 原生 handler 用法）
		c.Set("UserID", claims.UserID)
		c.Set("Username", claims.Username)
		c.Set("Email", claims.Username)
		c.Set("Scope", claims.Scope)
		c.Set("ClientID", claims.ClientID)

		c.Next()
	}
}
