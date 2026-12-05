# LandcUserManager

统一用户中心（LUM）：用户注册、认证、信息管理与第三方登录，是 LandcSSO 的底层用户数据源。

## 功能

| 领域 | 能力 |
| --- | --- |
| 账号 | 注册（用户名/邮箱/手机号）、密码登录、验证码登录、第三方登录 |
| 资料 | 查询、更新、改密、重置密码 |
| 安全 | bcrypt 密码哈希、设备指纹、可信设备、新设备与异地登录识别、验证码限流、**登录失败计数与账号临时锁定、防用户名/邮箱枚举** |
| 记录 | 登录历史、可信设备列表 |
| 第三方 | 微信、GitHub、支付宝、钉钉 |
| 通用 | 邮箱/短信验证码发送 |

## 技术栈

- **框架**：`github.com/LandcLi/landc-go/frame`（配置 / DB / 缓存 / JWT / DI / Web / 健康检查）
- **Web**：Gin；路由由 `meta.Meta` 标签声明，框架自动注册
- **数据库**：SQLite（默认，纯 Go 驱动，零外部依赖）或 MySQL（生产）
- **缓存**：Redis（可选，缺失时自动降级为进程内 LRU）
- **日志**：`landc-go/log`

## 快速开始

```bash
cp config.example.yml config.yaml
go run .
```

默认使用 SQLite，首次启动会在 `data/landc_user_manager.db` 自动建库建表，无需 MySQL/Redis。
启动后：

```bash
curl http://127.0.0.1:18081/health
```

注册一个用户（`authType: PASSWORD` 时无需验证码）：

```bash
curl -X POST http://127.0.0.1:18081/api/user/register \
  -H 'Content-Type: application/json' \
  -d '{
    "identifier": "admin",
    "password": "Passw0rd!",
    "verifyCode": "PASSWORD",
    "authType": "PASSWORD",
    "verifyType": "USERNAME",
    "ip": "127.0.0.1",
    "deviceFingerprint": "local-dev",
    "userAgent": "curl"
  }'
```

### 切换到 MySQL / Redis（生产）

```yaml
database:
  driver: "mysql"
  dsn: "user:password@tcp(127.0.0.1:3306)/landc_user_manager?charset=utf8mb4&parseTime=True&loc=Local"
  auto_migrate: false          # 生产由 sqls/init.sql 建表

redis:
  addr: "localhost:6379"
```

```bash
mysql -u root -p < sqls/init.sql
```

### 作为库嵌入（进程内模式）

LandcSSO 通过库模式复用本系统，无需额外 HTTP 跳转：

```go
import (
    "github.com/LandcLi/LandcUserManager/serverlib"
    "github.com/LandcLi/landc-go/frame/pkg/web"
)

server := web.New()
if err := serverlib.RegisterToRouter(server); err != nil {  // 含建表、鉴权中间件、第三方适配器
    return err
}
```

宿主进程需先完成框架 bootstrap（配置 / DB / 缓存 / JWT）。`serverlib` 只装配、不接管：
不会创建 engine、不会调用 `Run`，调用方仍可继续追加自有路由。

## API

所有接口为 `POST` + JSON。

| 路径 | 说明 | 鉴权 |
| --- | --- | --- |
| `/api/user/register` | 注册并直接签发令牌 | 否 |
| `/api/user/login` | 登录（密码 / 验证码 / 第三方） | 否 |
| `/api/common/send-verify-code` | 发送邮箱或短信验证码 | 否 |
| `/api/user/reset-password` | 验证码重置密码 | 否 |
| `/api/user/get-user-info` | 查询当前用户 | 是 |
| `/api/user/update-user-info` | 更新资料 | 是 |
| `/api/user/change-password` | 修改密码 | 是 |
| `/api/user/login-record` | 记录登录历史与可信设备 | 是 |
| `/api/user/deactivate` | 注销（自我删除，要密码；不可逆，级联撤销凭据） | 是 |

响应约定：成功直接返回业务对象（HTTP 200），不额外包 `{code,data}` 外壳；
失败返回非 2xx + `{"code":<业务错误码>,"message":"..."}`（框架统一错误体）。

`Login` 响应中的 `isNewDevice` / `differentLocation` 供 SSO 决定是否下发临时令牌：
新设备或异地登录需二次兑换，详见 `LandcSSO` 的临时令牌机制。

### 令牌什么时候失效

令牌是签名的无状态快照，**签名有效不等于仍然可用**。Auth 中间件每次请求回查一次用户：

| 情形 | 什么时候失效 |
| --- | --- |
| 注销（`Status=2`）／被管理员禁用（`Status=0`） | 下一次请求起（401） |
| 改密 / 重置密码 | 同一秒之后的请求起（401）—— 依据是 `iat` 早于 `password_changed_at` |
| 退出登录 | 不在本服务：令牌由 SSO 签发与吊销，调 SSO 的 `logout` / `revoke-token` |

改密判定用「令牌签发时间」与「用户表里的改密时刻」比较，不是版本号计数：
JWT 只有秒精度，**改密同一秒内签发的令牌会放行**（窗口 ≤ 1 秒）。这是精度换来的，
不是语义放水 —— 真正的攻击面是改密前几分钟/几小时签发的那些。

`GetUserInfoResponse.password_changed_at` 把同一事实暴露给调用方（当前 SSO 不用它，
它走的是下面的撤销端点；这个字段留给需要本地判定的消费方）。

### 错误码

失败响应体是 `{"code":<码>,"message":"..."}`。下表是**本服务会返回的全部码**
（框架通用码取值见 `landc-go/api` 的 `core/errors.go`；`60429` 是本服务自定义段）：

| 码 | 含义 | 什么时候出现 |
| --- | --- | --- |
| 40000 | 请求格式错 | body 不是合法 JSON |
| 40001 | 参数不合法 | `authType` / `verifyType` / 标识符格式不对 |
| 40100 | 凭据错误 | 登录失败统一用它（**不区分**用户不存在与密码错误，防枚举）；未带/带错令牌 |
| 40300 | 无权限 | 账号被管理员禁用或已注销，令牌仍有效也不放行 |
| 40400 | 不存在 | 按 ID 查用户查不到 |
| 40900 | 冲突 | 注册时用户名/邮箱/手机号已被占用 |
| 42201 | 校验失败 | 验证码错误、过期或不存在 |
| 50000 | 内部错误 | 未分类的服务端异常 |
| 50001 | 数据库错误 | 写入/更新失败 |
| 50002 | 外部接口失败 | 邮件/短信验证码渠道发送失败 |
| 50300 | 依赖不可用 | 注销/改密时**凭据撤销失败**（见下一节），此时账号未被改动，可直接重试 |
| 60429 | 账号临时锁定 | 连续失败达阈值；`message` 与详情里带 `retry_after_seconds` |

`60429` 是 `core.ErrorCodeCustomMin + 429` 推导出来的，不是字面量 —— 搜代码要搜
`ErrorCodeAccountLocked`。

### 注销/改密为什么可能返回 503

配了 `other.credential_revocation` 之后，注销/改密/重置密码会先通知每一处凭据体系：
SSO 撤销该账号的全部令牌、票据服务撤销该账号的全部票。**任一目标失败，整个操作
返回 503 且不做任何本地变更**（fail-closed）。

理由：凭据是离线可用的（票本地验签、令牌不看主体在不在），不撤它们就会出现
「注销成功、旧票还能读」「改密成功、旧令牌还能换新票」。此时返回 success 等于骗用户。
顺序是**先撤凭据、后改本地状态**：撤了没改成，用户重登即可；改成了没撤，洞就回来了。


## 配置

配置项见 `config.example.yml`，要点：

- `database.auto_migrate: true` 时启动自动建表（开发/测试），生产建议关闭；
- `redis.addr` 留空即使用进程内缓存，仅单实例部署可用；
- `jwt.secret` 长度需 ≥ 32，生产用环境变量 `LANDC_JWT_SECRET` 注入；
- `email` / `sms` 未配置时对应验证码渠道不可用（密码登录不受影响）；
- `login_security` 控制登录失败锁定：默认连续 5 次失败锁 15 分钟，到期自动解锁。
  计数与锁定状态存于缓存 —— 配了 Redis 则多实例共享，否则仅进程内有效
  （多实例部署若要全局一致的锁定，必须配置 Redis）。

## 目录结构

```
api/                 接口定义（请求/响应 + meta 路由标签）
dao/                 数据访问接口
internal/
  controller/        控制器（注册到 DI）
  dao_impl/          DAO 实现
  service_impl/      业务实现
  middleware/        鉴权中间件
  cmd/               独立部署入口
model/               数据模型
serverlib/           库模式入口（含 EnsureSchema / Models）
service/             服务接口
sdk/                 HTTP 远程 SDK
sqls/                MySQL 初始化脚本
tests/               单元测试（mock）与 tests/sqlite（SQLite 集成冒烟）
```

## 测试

```bash
go test ./...            # 单元测试 + SQLite 集成冒烟
go vet ./...
```

`tests/sqlite` 使用临时目录中的真实 SQLite 文件，覆盖建表、注册、登录、密码哈希、登录历史落库、
登录失败锁定与防枚举。

## 安全语义（登录）

- **统一凭据错误**：`/api/user/login` 对「用户不存在」与「密码错误」返回**同一个**错误
  （code `40100`，message `invalid credentials`），防止攻击者批量枚举用户名。
  需要区分时只看服务端日志 / `login_histories.identifier`。
- **找回密码防枚举**：`SendResetPasswordCode` 对未注册邮箱返回成功，
  客户端统一提示「如果该邮箱已注册，验证码已发送」。
- **失败锁定**：密码登录按标识符（邮箱/手机号/用户名，大小写不敏感）累计连续失败次数，
  达到 `login_security.max_failed_attempts` 即临时锁定，锁定期内**正确密码也拒绝**；
  锁定返回自定义错误码 `60429`（`retry_after_seconds` 详情）。改密 / 重置密码会解除锁定。

## 许可证

MIT，见 [LICENSE](LICENSE)。
