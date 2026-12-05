package sqlite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	framedb "github.com/LandcLi/landc-go/frame/pkg/db"
	"github.com/LandcLi/landc-go/frame/pkg/web"
	"github.com/gin-gonic/gin"

	userv1 "github.com/LandcLi/LandcUserManager/api/user/v1"
	"github.com/LandcLi/LandcUserManager/model"
	"github.com/LandcLi/LandcUserManager/serverlib"
	"github.com/LandcLi/LandcUserManager/service"
)

// 令牌失效的两条判据（D053）。
//
// 这组必须走**带 Auth 中间件的 HTTP 链路**，不能只调 service：
// 令牌失效是中间件的判断，服务层根本看不到令牌。只验 service 会得到
// 「改密返回 nil」这种永远为真的结论 —— 而用户看到的是「改完密码旧令牌照样能用」。
//
// 每个用例都带正向对照（失效前必须能用），否则「一律 401」的实现也能全绿。

// newAuthEngine 装配与独立部署一致的中间件链，返回可直接 ServeHTTP 的引擎。
func newAuthEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s := web.New()
	if err := serverlib.RegisterToRouter(s); err != nil {
		t.Fatalf("RegisterToRouter: %v", err)
	}
	return s.Engine()
}

// callGetUserInfo 带令牌调一个需要登录的端点，返回 HTTP 状态码。
func callGetUserInfo(t *testing.T, engine *gin.Engine, token string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]any{})
	req, _ := http.NewRequest(http.MethodPost, "/api/user/get-user-info", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w.Code
}

func TestPasswordChangeInvalidatesOlderTokens(t *testing.T) {
	setupSQLiteEnv(t)
	ctx := context.Background()

	const (
		username = "pw_change_user"
		oldPw    = "OldPassw0rd!"
		newPw    = "NewPassw0rd!"
	)
	userID := registerUser(t, username, oldPw)

	// 取一枚「改密之前」签发的令牌。
	login, err := service.GetUserService().Login(ctx, &userv1.LoginRequest{
		Identifier: username, AuthCode: oldPw, AuthType: "PASSWORD", VerifyType: "USERNAME",
		IP: "127.0.0.1", DeviceFingerprint: "pw-change-fp", UserAgent: "pw-change-test",
	})
	if err != nil {
		t.Fatalf("登录: %v", err)
	}
	oldToken := login.Token
	if oldToken == "" {
		t.Fatal("登录没返回令牌")
	}

	engine := newAuthEngine(t)
	if code := callGetUserInfo(t, engine, oldToken); code != http.StatusOK {
		t.Fatalf("改密前旧令牌应可用（正向对照），实际 %d", code)
	}

	// iat 只有秒精度，而改密时刻也是秒 —— 同一秒内两者相等会被判成「不比密码旧」。
	// 等过一秒，让「改密前」与「改密后」落在两个不同的秒上。
	// 这不是测试技巧，而是语义边界本身：同一秒内的令牌一律放行（见 tokenIssuedBefore）。
	time.Sleep(1100 * time.Millisecond)

	if err := service.GetUserService().ChangePassword(ctx, userID, oldPw, newPw); err != nil {
		t.Fatalf("改密: %v", err)
	}

	if code := callGetUserInfo(t, engine, oldToken); code != http.StatusUnauthorized {
		t.Errorf("改密后旧令牌应 401，实际 %d（这就是「改密不踢下线」的洞）", code)
	}

	// 正向对照：重新登录拿到的新令牌必须可用 —— 否则这条「失效」是
	// 用「谁都进不去」换来的，那不是修好了。
	login2, err := service.GetUserService().Login(ctx, &userv1.LoginRequest{
		Identifier: username, AuthCode: newPw, AuthType: "PASSWORD", VerifyType: "USERNAME",
		IP: "127.0.0.1", DeviceFingerprint: "pw-change-fp", UserAgent: "pw-change-test",
	})
	if err != nil {
		t.Fatalf("用新密码登录: %v", err)
	}
	if code := callGetUserInfo(t, engine, login2.Token); code != http.StatusOK {
		t.Errorf("新令牌应可用，实际 %d", code)
	}
}

func TestDeactivatedAccountTokensRejected(t *testing.T) {
	setupSQLiteEnv(t)
	ctx := context.Background()

	const (
		username = "deactivated_token_user"
		password = "Passw0rd!"
	)
	userID := registerUser(t, username, password)

	login, err := service.GetUserService().Login(ctx, &userv1.LoginRequest{
		Identifier: username, AuthCode: password, AuthType: "PASSWORD", VerifyType: "USERNAME",
		IP: "127.0.0.1", DeviceFingerprint: "deact-fp", UserAgent: "deact-test",
	})
	if err != nil {
		t.Fatalf("登录: %v", err)
	}

	engine := newAuthEngine(t)
	if code := callGetUserInfo(t, engine, login.Token); code != http.StatusOK {
		t.Fatalf("注销前令牌应可用（正向对照），实际 %d", code)
	}

	if err := service.GetUserService().Deactivate(ctx, userID, password); err != nil {
		t.Fatalf("注销: %v", err)
	}

	if code := callGetUserInfo(t, engine, login.Token); code != http.StatusUnauthorized {
		t.Errorf("注销后令牌应 401，实际 %d", code)
	}
}

// 改密时刻要能从用户档案读出来 —— SSO 靠它判定「令牌比密码旧」。
// 这个字段漏传的表现是「改密后旧令牌在 SSO 侧照样能用」，
// 而 LUM 侧单测全绿（因为 LUM 自己看的是库里那列，不是接口返回的值）。
func TestGetUserInfoExposesPasswordChangedAt(t *testing.T) {
	setupSQLiteEnv(t)
	ctx := context.Background()

	const (
		username = "pca_user"
		oldPw    = "OldPassw0rd!"
		newPw    = "NewPassw0rd!"
	)
	userID := registerUser(t, username, oldPw)

	u, err := service.GetUserService().GetUserInfo(ctx, userID)
	if err != nil {
		t.Fatalf("GetUserInfo: %v", err)
	}
	if !u.PasswordChangedAt.IsZero() {
		t.Errorf("从未改密时应为零值，实际 %v", u.PasswordChangedAt)
	}

	time.Sleep(1100 * time.Millisecond)
	if err := service.GetUserService().ChangePassword(ctx, userID, oldPw, newPw); err != nil {
		t.Fatalf("改密: %v", err)
	}

	var row model.User
	if err := framedb.GetDB().Where("id = ?", userID).First(&row).Error; err != nil {
		t.Fatalf("读用户行: %v", err)
	}
	if row.PasswordChangedAt.IsZero() {
		t.Fatal("改密后 password_changed_at 仍是零值：中间件与 SSO 都判不出旧令牌")
	}
}
