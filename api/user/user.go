package user

import (
	"context"

	"github.com/LandcLi/landc-go/frame/pkg/di"

	v1 "github.com/LandcLi/LandcUserManager/api/user/v1"
)

// UserController defines the user management interface.
// Both local implementation and remote SDK implement this interface.
type UserController interface {
	Login(ctx context.Context, req *v1.LoginRequest) (*v1.LoginResponse, error)
	Register(ctx context.Context, req *v1.RegisterRequest) (*v1.RegisterResponse, error)
	LoginRecord(ctx context.Context, req *v1.LoginRecordRequest) (*v1.LoginRecordResponse, error)
	GetUserInfo(ctx context.Context, req *v1.GetUserInfoRequest) (*v1.GetUserInfoResponse, error)
	UpdateUserInfo(ctx context.Context, req *v1.UpdateUserInfoRequest) (*v1.UpdateUserInfoResponse, error)
	ChangePassword(ctx context.Context, req *v1.ChangePasswordRequest) (*v1.ChangePasswordResponse, error)
	ResetPassword(ctx context.Context, req *v1.ResetPasswordRequest) (*v1.ResetPasswordResponse, error)
	// Deactivate 注销账号（自我删除）。不可逆：凭据失效、标识符让出、PII 清空。
	Deactivate(ctx context.Context, req *v1.DeactivateRequest) (*v1.DeactivateResponse, error)
}

// UserGateway is the service gateway for user management.
// It provides automatic Gin handler generation and remote proxy support.
//
// Local mode (in init() of controller implementation):
//
//	user.UserGateway.Provide(localImpl)
//
// Remote mode (in main.go): (need to run 'landc gen proxy' first to generate proxy code)
//
//	user.UserGateway.ProvideRemote("http://user-service:8081")
//
// Generated proxy code lives in the same package as the interface.
// After registration, call sites are identical:
//
//	ctrl := user.UserGateway.Get()
//	resp, err := ctrl.Login(ctx, req)
var UserGateway = di.NewGateway[UserController]("user.controller")

// GetUserController returns the registered UserController implementation.
// Kept for backward compatibility with existing code (e.g., SSO's auth controller).
func GetUserController() UserController {
	return UserGateway.Get()
}

// RegisterUserController registers a UserController implementation.
// Kept for backward compatibility.
func RegisterUserController(impl UserController) {
	UserGateway.Provide(impl)
}
