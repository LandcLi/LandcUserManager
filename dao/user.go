package dao

import (
	"context"
	"time"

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

	// MarkPasswordChanged 改写密码哈希并记录改密时刻。
	//
	// 与 MarkDeactivated 同一类做法，理由也相同：`Update` 是 `Updates(struct)`，
	// 而 `password_changed_at` 是零值合法字段（第一次改密时旧值是零）——
	// 走 struct 形式会「看起来改了密码，但时间戳没写」，结果是旧令牌照样有效，
	// 而且所有测试都绿。用 map 显式写两列。
	//
	// 写完必须清 `user:id:<id>` 缓存：Auth 中间件每次请求都按缓存读这个用户，
	// 不清的话改密后最多 `user_cache_expire` 秒内旧令牌仍然放行 ——
	// 表现成「改密有时候能踢下线、有时候不能」，最难查的那种间歇性。
	MarkPasswordChanged(ctx context.Context, userID uint, hashedPassword string, changedAt time.Time) error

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
