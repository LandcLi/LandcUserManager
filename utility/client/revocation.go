package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// 账号凭据撤销钩子。
//
// # 它解决什么
//
// 「以这个人为凭据的东西」散落在好几个服务里：
//   - SSO 的令牌（tokens 表，签出去就与账号解绑了）；
//   - 票据服务给 agent 签的票（自包含 ed25519，数据平面本地验签、只查撤销表）。
//
// 这两类凭据的共同点是：**不看主体还在不在**。所以账号侧的注销/改密碰不到
// 它们 —— 实测过：注销后旧票仍能读，改密后旧令牌仍 active（D053）。
//
// 唯一能停掉它们的是各自服务的撤销表。账号系统因此需要一个出口：
// 在改密/注销成功之前，通知每一处「这个人的凭据全部作废」。
//
// # 为什么不直接写别人的库
//
// 因为那不是「撤销」，是「越权改数据」：票据撤销还要重写导给数据平面的文件，
// 令牌撤销还要写缓存。每个服务知道自己的凭据怎么撤，账号系统只负责说
// 「这个人不该再持有任何凭据」。所以这里是**通知**，不是操作。
//
// # 为什么是「全部成功才算成功」
//
// 只要有一处没撤掉，用户看到的就是「我注销了，但那个东西还能用」。
// 所以任一目标失败 → 整个操作失败（fail-closed），由调用方报错让用户重试。
type CredentialRevocationConfig struct {
	// ServiceKey 是服务间调用凭证，随请求以 X-Service-Key 头发送。
	// 必须与各目标服务的入站密钥（如 ServiceAuth.Key）一致。
	//
	// 配了 targets 却没配 key 视为配置错误（调用必然 401），由调用方报错
	// 而不是静默跳过 —— 「配了一半」看上去接了级联撤销，实际每次都失败。
	ServiceKey string `yaml:"service_key" json:"service_key"`

	// TimeoutSeconds 是**单个目标**的调用超时，默认 5 秒。
	//
	// 为什么这么短：它挡在注销/改密的同步路径上。撤销端点正常几十毫秒；
	// 5 秒还没回来基本可以判定「对方挂了或网络不通」，此时让用户重试
	// 比让他干等 30 秒好。
	TimeoutSeconds int `yaml:"timeout_seconds" json:"timeout_seconds"`

	// Targets 是撤销目标列表。空 = 不启用（保持旧行为，启动时 warn）。
	//
	// 每个目标是一个**完整 URL**（含路径），因为不同服务的端点路径不同：
	//   - LandcSSO：      http://127.0.0.1:8080/auth/revoke-user-tokens
	//   - LandcPermission：http://127.0.0.1:8082/api/ticket/revoke-account
	// 请求体统一是 {"user_id":N,"reason":"..."} —— 两个端点都认这个形状。
	Targets []CredentialRevocationTarget `yaml:"targets" json:"targets"`
}

// CredentialRevocationTarget 是一个撤销目标。
type CredentialRevocationTarget struct {
	// Name 只用于日志与错误信息（「sso-tokens」失败 vs 「note-tickets」失败）。
	// 没有它，多目标部署下报错只有 URL，排查时还得自己对照配置。
	Name string `yaml:"name" json:"name"`
	// URL 是完整端点地址。
	URL string `yaml:"url" json:"url"`
}

// Enabled 表示是否配置了撤销钩子。
func (c CredentialRevocationConfig) Enabled() bool { return len(c.Targets) > 0 }

// DefaultCredentialRevocationTimeout 是未配置 timeout_seconds 时的默认值。
const DefaultCredentialRevocationTimeout = 5 * time.Second

// serviceKeyHeader 与服务间调用凭证的请求头名（LandcSSO / LandcPermission 同名）。
const serviceKeyHeader = "X-Service-Key"

// RevokeUserCredentials 通知所有目标撤销该账号名下的全部凭据。
//
// 返回 nil 的两种情形：全部目标成功；或者压根没配置（不启用）。
// 其余一切（未配密钥、某目标网络错/非 200/业务码非 10000）都是 error ——
// 调用方据此中止注销/改密。
//
// 多目标时**逐个调用并汇总错误**：一个失败不影响其余目标继续撤 ——
// 能撤的先撤掉，剩下的留给用户重试（重试是幂等的，撤销本身也幂等）。
func RevokeUserCredentials(ctx context.Context, cfg CredentialRevocationConfig, userID uint, reason string) error {
	if !cfg.Enabled() {
		return nil
	}
	if strings.TrimSpace(cfg.ServiceKey) == "" {
		return fmt.Errorf("凭据撤销钩子配置不完整：配了 targets 却没配 service_key（调用必然 401）")
	}
	if userID == 0 {
		return fmt.Errorf("凭据撤销钩子：userID 不能为 0")
	}

	body, err := json.Marshal(map[string]any{"user_id": userID, "reason": reason})
	if err != nil {
		return err
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = DefaultCredentialRevocationTimeout
	}
	// 每个目标各自一个 client：超时是钩子自己的配置，不污染共享的
	// GetHTTPClient（那是给第三方登录用的、超时来自 http_client.timeout）。
	hc := &http.Client{Timeout: timeout}

	var failures []string
	for _, t := range cfg.Targets {
		name := strings.TrimSpace(t.Name)
		if name == "" {
			name = strings.TrimSpace(t.URL)
		}
		if err := postRevoke(ctx, hc, name, t.URL, cfg.ServiceKey, body); err != nil {
			failures = append(failures, err.Error())
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("凭据撤销未全部成功（%d/%d）：%s",
			len(failures), len(cfg.Targets), strings.Join(failures, "；"))
	}
	return nil
}

// postRevoke 调单个目标。
func postRevoke(ctx context.Context, hc *http.Client, name, url, key string, body []byte) error {
	url = strings.TrimSpace(url)
	if url == "" {
		return fmt.Errorf("%s: url 为空", name)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: 构造请求失败: %w", name, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(serviceKeyHeader, key)

	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s: 调用失败: %w", name, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d: %s", name, resp.StatusCode, snippet(raw))
	}

	// 封套是 {code, message, data}，code=10000 才是成功。
	// 只看 HTTP 200 会漏掉「业务层拒绝但网关回 200」的部署形态。
	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("%s: 响应无法解析: %s", name, snippet(raw))
	}
	if out.Code != 10000 {
		return fmt.Errorf("%s: 业务失败 code=%d message=%q", name, out.Code, out.Message)
	}
	return nil
}

// snippet 截断响应体，避免把整页 HTML 错误塞进日志。
func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}
