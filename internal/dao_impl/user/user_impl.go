package user

import (
	"context"
	"fmt"
	"time"

	"github.com/LandcLi/LandcUserManager/dao"
	"github.com/LandcLi/LandcUserManager/model"
	framecache "github.com/LandcLi/landc-go/frame/pkg/cache"
	framedb "github.com/LandcLi/landc-go/frame/pkg/db"
	"github.com/LandcLi/landc-go/frame/pkg/di"
)

func init() {
	di.Provide[dao.UserDao]("user.dao", NewUserImpl())
}

type userImpl struct{}

func NewUserImpl() *userImpl {
	return &userImpl{}
}

func (r *userImpl) cache(ctx context.Context) framecache.Cache {
	return framecache.GetCacheFrom(ctx)
}

// Create 创建用户
func (r *userImpl) Create(ctx context.Context, user *model.User) (*model.User, error) {
	err := framedb.GetDBFrom(ctx).Create(user).Error
	if err != nil {
		return nil, err
	}
	return user, nil
}

// FindByID 根据ID查找用户（带缓存）
func (r *userImpl) FindByID(ctx context.Context, id uint) (*model.User, error) {
	c := r.cache(ctx)
	if c != nil {
		cacheKey := fmt.Sprintf("user:id:%d", id)
		var user model.User
		if err := c.GetObject(ctx, cacheKey, &user); err == nil {
			// 缓存中的 Password 因 json:"-" 被序列化排除；
			// 敏感操作（修改密码等）需要完整记录，缺失时回源 DB 补齐。
			if user.Password == "" {
				if dbErr := framedb.GetDBFrom(ctx).First(&user, id).Error; dbErr != nil {
					return nil, dbErr
				}
			}
			return &user, nil
		}
	}

	var user model.User
	err := framedb.GetDBFrom(ctx).First(&user, id).Error
	if err != nil {
		return nil, err
	}

	if c := r.cache(ctx); c != nil {
		cacheKey := fmt.Sprintf("user:id:%d", id)
		_ = c.SetObject(ctx, cacheKey, user, time.Hour)
	}

	return &user, nil
}

// FindByUsername 根据用户名查找用户（带缓存）
func (r *userImpl) FindByUsername(ctx context.Context, username string) (*model.User, error) {
	c := r.cache(ctx)
	if c != nil {
		cacheKey := fmt.Sprintf("user:username:%s", username)
		var user model.User
		if err := c.GetObject(ctx, cacheKey, &user); err == nil {
			return &user, nil
		}
	}

	var user model.User
	err := framedb.GetDBFrom(ctx).Where("username = ?", username).First(&user).Error
	if err != nil {
		return nil, err
	}

	if c := r.cache(ctx); c != nil {
		cacheKey := fmt.Sprintf("user:username:%s", username)
		_ = c.SetObject(ctx, cacheKey, user, time.Hour)
	}

	return &user, nil
}

// FindByUsernameFromDB 跳过缓存，直接查库
func (r *userImpl) FindByUsernameFromDB(ctx context.Context, username string) (*model.User, error) {
	var user model.User
	err := framedb.GetDBFrom(ctx).Where("username = ?", username).First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// FindByEmailFromDB 跳过缓存，直接查库
func (r *userImpl) FindByEmailFromDB(ctx context.Context, email string) (*model.User, error) {
	var user model.User
	err := framedb.GetDBFrom(ctx).Where("email = ?", email).First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// FindByPhoneFromDB 跳过缓存，直接查库
func (r *userImpl) FindByPhoneFromDB(ctx context.Context, phone string) (*model.User, error) {
	var user model.User
	err := framedb.GetDBFrom(ctx).Where("phone = ?", phone).First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// FindByEmail 根据邮箱查找用户（带缓存）
func (r *userImpl) FindByEmail(ctx context.Context, email string) (*model.User, error) {
	c := r.cache(ctx)
	if c != nil {
		cacheKey := fmt.Sprintf("user:email:%s", email)
		var user model.User
		if err := c.GetObject(ctx, cacheKey, &user); err == nil {
			return &user, nil
		}
	}

	var user model.User
	err := framedb.GetDBFrom(ctx).Where("email = ?", email).First(&user).Error
	if err != nil {
		return nil, err
	}

	if c := r.cache(ctx); c != nil {
		cacheKey := fmt.Sprintf("user:email:%s", email)
		_ = c.SetObject(ctx, cacheKey, user, time.Hour)
	}

	return &user, nil
}

// FindByPhone 根据手机号查找用户（带缓存）
func (r *userImpl) FindByPhone(ctx context.Context, phone string) (*model.User, error) {
	c := r.cache(ctx)
	if c != nil {
		cacheKey := fmt.Sprintf("user:phone:%s", phone)
		var user model.User
		if err := c.GetObject(ctx, cacheKey, &user); err == nil {
			return &user, nil
		}
	}

	var user model.User
	err := framedb.GetDBFrom(ctx).Where("phone = ?", phone).First(&user).Error
	if err != nil {
		return nil, err
	}

	if c := r.cache(ctx); c != nil {
		cacheKey := fmt.Sprintf("user:phone:%s", phone)
		_ = c.SetObject(ctx, cacheKey, user, time.Hour)
	}

	return &user, nil
}

// Update 更新用户并刷新缓存。
// 使用 Updates（仅非零字段）而非 Save（全字段覆盖），
// 避免因缓存/业务传入的零值字段（如 Password 为空）覆盖数据库中的既有值。
func (r *userImpl) Update(ctx context.Context, user *model.User) (*model.User, error) {
	if user.ID == 0 {
		return nil, fmt.Errorf("user update requires non-zero ID")
	}
	err := framedb.GetDBFrom(ctx).Updates(user).Error
	if err != nil {
		return nil, err
	}

	// 重新读取完整记录（含密码），确保返回与缓存一致
	var fresh model.User
	if err := framedb.GetDBFrom(ctx).First(&fresh, user.ID).Error; err != nil {
		return nil, err
	}

	c := r.cache(ctx)
	if c != nil {
		if fresh.ID != 0 {
			_ = c.SetObject(ctx, fmt.Sprintf("user:id:%d", fresh.ID), fresh, time.Hour)
		}
		if fresh.Username != "" {
			_ = c.SetObject(ctx, fmt.Sprintf("user:username:%s", fresh.Username), fresh, time.Hour)
		}
		if fresh.Email != "" {
			_ = c.SetObject(ctx, fmt.Sprintf("user:email:%s", fresh.Email), fresh, time.Hour)
		}
		if fresh.Phone != "" {
			_ = c.SetObject(ctx, fmt.Sprintf("user:phone:%s", fresh.Phone), fresh, time.Hour)
		}
	}

	return &fresh, nil
}

// Delete 删除用户并清除缓存
func (r *userImpl) Delete(ctx context.Context, id uint) error {
	var user model.User
	if err := framedb.GetDBFrom(ctx).First(&user, id).Error; err == nil {
		if c := r.cache(ctx); c != nil {
			_ = c.Delete(ctx, fmt.Sprintf("user:id:%d", id),
				fmt.Sprintf("user:username:%s", user.Username),
				fmt.Sprintf("user:email:%s", user.Email),
				fmt.Sprintf("user:phone:%s", user.Phone),
			)
		}
	}

	return framedb.GetDBFrom(ctx).Delete(&model.User{}, id).Error
}

// MarkDeactivated 把账号写成注销态，并**按旧标识符**清缓存。
//
// 两个坑都在这里一次性挡住：
//  1. 不能走 `Updates(struct)` —— 零值被跳过，`email=""` 这种清空会静默不生效。
//     用 map 形式显式写每一列。
//  2. 不能走 `ClearUserCache(user)` —— 调用方传进来的 user 已经被改写，
//     按它算出来的键是**新**键；旧键（`user:email:旧邮箱`、`user:username:旧名`）
//     会带着注销前的对象在缓存里活到过期，那就是「注销之后还能用旧邮箱登录」。
func (r *userImpl) MarkDeactivated(
	ctx context.Context, user *model.User, oldUsername, oldEmail, oldPhone string,
) error {
	fields := map[string]any{
		"username": user.Username,
		"password": user.Password,
		"email":    "",
		"phone":    "",
		"nickname": "",
		"avatar":   "",
		"status":   user.Status,
	}
	if err := framedb.GetDBFrom(ctx).Model(&model.User{}).
		Where("id = ?", user.ID).Updates(fields).Error; err != nil {
		return err
	}

	c := r.cache(ctx)
	if c == nil {
		return nil
	}
	keys := []string{
		fmt.Sprintf("user:id:%d", user.ID),
		fmt.Sprintf("user:username:%s", user.Username), // 新键，可能已被 MarkDeactivated 之前的读操作写入
	}
	for _, old := range []string{oldUsername, oldEmail, oldPhone} {
		if old == "" {
			continue
		}
		keys = append(keys,
			"user:username:"+old,
			"user:email:"+old,
			"user:phone:"+old,
		)
	}
	return c.Delete(ctx, keys...)
}

// MarkPasswordChanged 改写密码哈希 + 改密时刻，并清掉按 ID 的缓存。
//
// 三个必须同时做到的点，缺一个就变成间歇性 bug：
//  1. 两列一起写（map 显式）：只写 password 的话，中间件那边的「令牌是否比
//     密码旧」永远比不出来；
//  2. 清 `user:id:<id>`：Auth 中间件每请求按缓存读用户，不清就是「最多
//     user_cache_expire 秒后才踢得掉」；
//  3. 不碰按邮箱/用户名/手机号的键：那些键里不含 password_changed_at 之外的
//     敏感信息（密码本身 json:"-" 不进缓存），但**含这个字段** ——
//     所以也要清，只是不必重建。删除全部键最省心，代价是下一次读回源一次库。
func (r *userImpl) MarkPasswordChanged(
	ctx context.Context, userID uint, hashedPassword string, changedAt time.Time,
) error {
	fields := map[string]any{
		"password":            hashedPassword,
		"password_changed_at": changedAt,
	}
	if err := framedb.GetDBFrom(ctx).Model(&model.User{}).
		Where("id = ?", userID).Updates(fields).Error; err != nil {
		return err
	}
	return r.clearUserCacheByID(ctx, userID)
}

// clearUserCacheByID 按 ID 清掉该用户所有缓存键。
//
// 旧的 ClearUserCache 需要一个完整的 user 对象才能算出键；改密路径手上只有
// ID（密码刚被改写，旧对象已经过期），所以这里按 ID 先查一次标识符再删。
// 查不到就不清 —— 那说明用户不存在，调用方随后会拿到错误。
func (r *userImpl) clearUserCacheByID(ctx context.Context, userID uint) error {
	c := r.cache(ctx)
	if c == nil {
		return nil
	}
	keys := []string{fmt.Sprintf("user:id:%d", userID)}

	var u model.User
	if err := framedb.GetDBFrom(ctx).Select("username", "email", "phone").
		First(&u, userID).Error; err == nil {
		if u.Username != "" {
			keys = append(keys, "user:username:"+u.Username)
		}
		if u.Email != "" {
			keys = append(keys, "user:email:"+u.Email)
		}
		if u.Phone != "" {
			keys = append(keys, "user:phone:"+u.Phone)
		}
	}
	return c.Delete(ctx, keys...)
}

// ClearUserCache 清除用户缓存
func (r *userImpl) ClearUserCache(ctx context.Context, user *model.User) error {
	c := r.cache(ctx)
	if c == nil {
		return nil
	}
	keys := []string{fmt.Sprintf("user:id:%d", user.ID)}
	if user.Username != "" {
		keys = append(keys, fmt.Sprintf("user:username:%s", user.Username))
	}
	if user.Email != "" {
		keys = append(keys, fmt.Sprintf("user:email:%s", user.Email))
	}
	if user.Phone != "" {
		keys = append(keys, fmt.Sprintf("user:phone:%s", user.Phone))
	}

	return c.Delete(ctx, keys...)
}

// List 分页获取用户列表
func (r *userImpl) List(ctx context.Context, page, pageSize int) ([]*model.User, int64, error) {
	var users []*model.User
	var total int64

	err := framedb.GetDBFrom(ctx).Model(&model.User{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	err = framedb.GetDBFrom(ctx).Offset(offset).Limit(pageSize).Find(&users).Error
	if err != nil {
		return nil, 0, err
	}

	return users, total, nil
}
