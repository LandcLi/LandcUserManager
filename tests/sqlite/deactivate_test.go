package sqlite_test

import (
	"context"
	"strings"
	"testing"

	"github.com/LandcLi/landc-go/api/core"
	framedb "github.com/LandcLi/landc-go/frame/pkg/db"

	userv1 "github.com/LandcLi/LandcUserManager/api/user/v1"
	"github.com/LandcLi/LandcUserManager/model"
	"github.com/LandcLi/LandcUserManager/service"
)

// TestDeactivateRevokesCredentialsAndFreesIdentifier 验证注销的四个后果。
//
// 注销是本产品里**唯一不可逆**的用户操作，所以每一条都要单独钉住 ——
// 只验「返回 success」等于什么都没验：一个把 Status 改了但密码还在的实现，
// 拿旧密码照样能登录回来。
func TestDeactivateRevokesCredentialsAndFreesIdentifier(t *testing.T) {
	setupSQLiteEnv(t)

	ctx := context.Background()
	const (
		username = "gone_user"
		password = "Passw0rd!"
	)
	userID := registerUser(t, username, password)

	// 先确认能登录，否则后面的「登录失败」可能是因为账号本来就有问题。
	if err := loginWithPassword(ctx, username, password, "USERNAME"); err != nil {
		t.Fatalf("注销前应能登录: %v", err)
	}

	// 密码错不能注销：注销不可逆，凭据没对上就不该动手。
	wrongErr := service.GetUserService().Deactivate(ctx, userID, "wrong-password")
	if code := errorCode(t, wrongErr); code != core.ErrorCodeUnauthorized {
		t.Fatalf("错误密码注销返回 code=%d, want %d（err=%v）",
			code, core.ErrorCodeUnauthorized, wrongErr)
	}

	if err := service.GetUserService().Deactivate(ctx, userID, password); err != nil {
		t.Fatalf("注销失败: %v", err)
	}

	// 1. 旧凭据进不来。期望 401（invalid credentials）而不是 404：
	// 登录路径对「账号不存在」一律回 401 防枚举，注销后的账号正好落在这一支 ——
	// 「已注销」和「从没存在过」对外必须同形，否则注销状态本身成了可探测信息。
	err := loginWithPassword(ctx, username, password, "USERNAME")
	if code := errorCode(t, err); code != core.ErrorCodeUnauthorized {
		t.Fatalf("注销后旧凭据登录返回 code=%d, want %d（err=%v）",
			code, core.ErrorCodeUnauthorized, err)
	}

	// 2. 行还在（登录历史靠它取证），状态是 2 而不是 0（0 是管理员禁用）。
	var user model.User
	if err := framedb.GetDB().Where("id = ?", userID).First(&user).Error; err != nil {
		t.Fatalf("注销后用户行不该被硬删除: %v", err)
	}
	if user.Status != 2 {
		t.Errorf("注销后 Status = %d, want 2", user.Status)
	}

	// 3. PII 与标识符都让出来了。
	if user.Email != "" || user.Phone != "" || user.Nickname != "" || user.Avatar != "" {
		t.Errorf("注销后 PII 未清空: email=%q phone=%q nickname=%q avatar=%q",
			user.Email, user.Phone, user.Nickname, user.Avatar)
	}
	if strings.Contains(user.Username, username) {
		t.Errorf("注销后用户名仍是 %q，应该让出原名（否则同名永远不能重新注册）", user.Username)
	}
	if !strings.HasPrefix(user.Username, "deleted_") {
		t.Errorf("注销后用户名 %q 应带 deleted_ 前缀便于识别", user.Username)
	}

	// 4. 同名可以重新注册 —— 这是「让出标识符」的可观察后果。
	if _, err := service.GetUserService().Register(ctx, &userv1.RegisterRequest{
		Identifier:        username,
		Password:          "NewPassw0rd!",
		AuthType:          "PASSWORD",
		VerifyType:        "USERNAME",
		IP:                "127.0.0.1",
		DeviceFingerprint: "deactivate-test-fp",
		UserAgent:         "deactivate-test",
	}); err != nil {
		t.Fatalf("注销后同名应能重新注册: %v", err)
	}
}

// TestDeactivateRejectsUnknownUser 注销一个不存在的 id 应该是 not_found，
// 不是 500，也不该 panic —— 控制器从 claims 取 id，历史令牌可能指向已删的号。
func TestDeactivateRejectsUnknownUser(t *testing.T) {
	setupSQLiteEnv(t)
	err := service.GetUserService().Deactivate(context.Background(), 999999, "whatever")
	if code := errorCode(t, err); code != core.ErrorCodeNotFound {
		t.Fatalf("不存在的用户注销返回 code=%d, want %d（err=%v）", code, core.ErrorCodeNotFound, err)
	}
}
