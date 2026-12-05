package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// 凭据撤销钩子的 HTTP 契约。
//
// 这层只验「怎么调」：方法、头、请求体、什么算成功、多目标怎么汇总。
// 「谁在什么时候调它」由 LUM 的服务层与端到端演练覆盖 —— 这里也去验业务顺序，
// 就变成两处断言同一件事，改一处忘一处。
func TestRevokeUserCredentialsContract(t *testing.T) {
	var (
		hits    int32
		gotHdr  string
		gotKey  string
		gotBody map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		gotHdr = r.Method + " " + r.URL.Path
		gotKey = r.Header.Get(serviceKeyHeader)
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":10000,"message":"ok","data":{"revoked":2}}`))
	}))
	defer srv.Close()

	cfg := CredentialRevocationConfig{
		ServiceKey: "k-123",
		Targets:    []CredentialRevocationTarget{{Name: "sso-tokens", URL: srv.URL + "/auth/revoke-user-tokens"}},
	}
	if err := RevokeUserCredentials(context.Background(), cfg, 42, "password-changed"); err != nil {
		t.Fatalf("应成功，实际: %v", err)
	}

	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("应调用 1 次，实际 %d", got)
	}
	if gotHdr != "POST /auth/revoke-user-tokens" {
		t.Errorf("请求形状不对: %q", gotHdr)
	}
	if gotKey != "k-123" {
		t.Errorf("X-Service-Key = %q, want k-123", gotKey)
	}
	if gotBody["user_id"] != float64(42) || gotBody["reason"] != "password-changed" {
		t.Errorf("请求体不对: %v", gotBody)
	}
}

// 未配置 = 不启用：一个请求都不该发出去。
func TestRevokeUserCredentialsDisabled(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := CredentialRevocationConfig{ServiceKey: "k"}
	if err := RevokeUserCredentials(context.Background(), cfg, 42, "x"); err != nil {
		t.Fatalf("未启用时不该报错: %v", err)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Error("未启用时不该发起请求")
	}
}

// 配了 targets 却没配 key：必须报错，不能静默跳过。
func TestRevokeUserCredentialsMissingKey(t *testing.T) {
	cfg := CredentialRevocationConfig{Targets: []CredentialRevocationTarget{{URL: "http://127.0.0.1:1/x"}}}
	err := RevokeUserCredentials(context.Background(), cfg, 42, "x")
	if err == nil || !strings.Contains(err.Error(), "service_key") {
		t.Fatalf("缺 service_key 应报错并说明原因，实际: %v", err)
	}
}

// 多目标：一个挂了，另一个仍要被调用；整体必须报错。
//
// 「遇错就 return」是最容易写出来的实现 —— 那样第一处失败之后，后面的凭据
// 就没人撤了。先撤能撤的，能让失败态暴露面更小，也让错误一次看到全部原因。
func TestRevokeUserCredentialsAggregatesTargetFailures(t *testing.T) {
	var reachableHits int32
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&reachableHits, 1)
		_, _ = w.Write([]byte(`{"code":10000,"message":"ok"}`))
	}))
	defer ok.Close()

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":40100,"message":"bad key"}`))
	}))
	defer bad.Close()

	cfg := CredentialRevocationConfig{ServiceKey: "k", Targets: []CredentialRevocationTarget{
		{Name: "sso-tokens", URL: bad.URL + "/auth/revoke-user-tokens"},
		{Name: "note-tickets", URL: ok.URL + "/api/ticket/revoke-account"},
	}}
	err := RevokeUserCredentials(context.Background(), cfg, 42, "x")
	if err == nil {
		t.Fatal("有目标失败时必须报错（否则注销会假装成功）")
	}
	if !strings.Contains(err.Error(), "sso-tokens") {
		t.Errorf("错误信息应点名失败的目标，实际: %v", err)
	}
	if atomic.LoadInt32(&reachableHits) != 1 {
		t.Errorf("第二个目标仍应被调用（能撤的先撤），实际 %d 次", reachableHits)
	}
}

// HTTP 200 但业务码不是 10000：也必须报错。
func TestRevokeUserCredentialsBusinessError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":50300,"message":"ticket service not configured"}`))
	}))
	defer srv.Close()

	cfg := CredentialRevocationConfig{ServiceKey: "k", Targets: []CredentialRevocationTarget{{URL: srv.URL}}}
	err := RevokeUserCredentials(context.Background(), cfg, 42, "x")
	if err == nil || !strings.Contains(err.Error(), "50300") {
		t.Fatalf("业务码非 10000 应报错，实际: %v", err)
	}
}
