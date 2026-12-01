package dao

import (
	"context"

	"github.com/LandcLi/LandcUserManager/model"
	"github.com/LandcLi/landc-go/frame/pkg/di"
)

// UserDao defines the user data access interface.
type UserDao interface {
	// Create creates a user
	Create(ctx context.Context, user *model.User) (*model.User, error)

	// FindByID finds user by ID
	FindByID(ctx context.Context, id uint) (*model.User, error)

	// FindByUsername finds user by username
	FindByUsername(ctx context.Context, username string) (*model.User, error)

	// FindByUsernameFromDB finds user by username directly from DB, skipping cache
	FindByUsernameFromDB(ctx context.Context, username string) (*model.User, error)

	// FindByEmailFromDB finds user by email directly from DB, skipping cache
	FindByEmailFromDB(ctx context.Context, email string) (*model.User, error)

	// FindByPhoneFromDB finds user by phone directly from DB, skipping cache
	FindByPhoneFromDB(ctx context.Context, phone string) (*model.User, error)

	// FindByEmail finds user by email
	FindByEmail(ctx context.Context, email string) (*model.User, error)

	// FindByPhone finds user by phone
	FindByPhone(ctx context.Context, phone string) (*model.User, error)

	// Update updates a user
	Update(ctx context.Context, user *model.User) (*model.User, error)

	// MarkDeactivated 把账号写成注销态（Status=2 + 凭据与 PII 清空）。
	//
	// 为什么要单独一个方法，而不是复用 Update：`Update` 走 gorm 的
	// `Updates(struct)`，**零值字段会被跳过** —— 于是 `email=""`、`nickname=""`
	// 这类「清空」静默不生效，看起来注销成功，实际上 PII 一个字段都没删。
	// 这里用 map 形式显式写每一列，允许写零值。
	//
	// 另外它必须按**旧标识符**清缓存：调用方此时手里的 user 已经被改过，
	// `ClearUserCache(user)` 只能删掉新键，`user:email:旧邮箱` 这类键会带着
	// 注销前的对象在缓存里活到过期 —— 那就是「注销之后还能用旧邮箱登录」。
	MarkDeactivated(ctx context.Context, user *model.User, oldUsername, oldEmail, oldPhone string) error

	// Delete deletes a user
	Delete(ctx context.Context, id uint) error

	// ClearUserCache clears user cache
	ClearUserCache(ctx context.Context, user *model.User) error

	// List gets user list
	List(ctx context.Context, page, pageSize int) ([]*model.User, int64, error)
}

func RegisterUserDao(impl UserDao) {
	di.Provide[UserDao]("user.dao", impl)
}

func GetUserDao() UserDao {
	return di.Require[UserDao]("user.dao")
}
