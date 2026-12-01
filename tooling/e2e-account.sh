#!/usr/bin/env bash
# 阶跃 2 · 出口条件三的账号那半句：「用户能自助完成注册 → 登录 → 忘记密码 → 注销」。
#
# 这一层的意义不是「接口能通」，而是**全程没有人介入**：验证码走真实的 SMTP
# 往返（本脚本起一个只负责收件的最小服务器），注销走真实的令牌，没有任何
# 「开发模式直出验证码」的旁路 —— 那种旁路一加，验的就不是用户走的那条路。
#
# 用法：
#   bash tooling/e2e-account.sh            # 构建后跑
#   bash tooling/e2e-account.sh --no-build # 用现有产物
#   KEEP=1 bash tooling/e2e-account.sh     # 保留临时目录（排查用）
#
# 退出码：0 全过｜1 有失败｜2 环境不满足
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BUILD=1
[ "${1:-}" = "--no-build" ] && BUILD=0

if [ -f "/z/software/conding/project/.workbuddy/skills/local-toolchain/scripts/toolchain-env.sh" ]; then
  set +u
  # shellcheck disable=SC1091
  source "/z/software/conding/project/.workbuddy/skills/local-toolchain/scripts/toolchain-env.sh" >/dev/null 2>&1
  set -u
fi

command -v go >/dev/null 2>&1 || { echo "找不到 go" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "找不到 python3" >&2; exit 2; }
command -v curl >/dev/null 2>&1 || { echo "找不到 curl" >&2; exit 2; }

PORT=$((18100 + RANDOM % 400))
SMTP_PORT=$((PORT + 1000))
W="$(mktemp -d)"
INBOX="$W/inbox"
mkdir -p "$INBOX" "$W/data" "$W/logs"

SMTP_PID=""
LUM_PID=""
cleanup() {
  [ -n "$LUM_PID" ] && kill "$LUM_PID" 2>/dev/null
  [ -n "$SMTP_PID" ] && kill "$SMTP_PID" 2>/dev/null
  if [ "${KEEP:-0}" = "1" ]; then
    echo "临时目录保留在 $W"
  else
    find "$W" -type f -delete 2>/dev/null
    find "$W" -depth -type d -exec rmdir {} + 2>/dev/null
  fi
}
trap cleanup EXIT

OK=0
BAD=0
# 框架的成功码是 10000（core.CodeSuccess），不是 0 —— 0 表示「没填」。
# 第一版按 0 写，于是「全部失败」看起来像「全部成功」。
OK_CODE=10000
check() { # 描述 期望 实际
  if [ "$2" = "$3" ]; then
    printf '  \033[32m✔\033[0m %s\n' "$1"
    OK=$((OK + 1))
  else
    printf '  \033[31m✗\033[0m %s\n      期望：%s\n      实际：%s\n' "$1" "$2" "$3"
    BAD=$((BAD + 1))
  fi
}

jget() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)" 2>/dev/null; }

# ---------------------------------------------------------------- 准备

LUM="$ROOT/lum-e2e"
if [ "$BUILD" -eq 1 ]; then
  echo "构建 LandcUserManager …"
  ( cd "$ROOT" && go build -o "$LUM" . ) || { echo "构建失败" >&2; exit 2; }
fi
# Windows 上 `go build -o lum-e2e` 生成的是 `lum-e2e.exe`，所以后缀判断要放在构建**之后**。
[ -x "$LUM.exe" ] && LUM="$LUM.exe"
[ -x "$LUM" ] || { echo "找不到可执行文件：$LUM（--no-build 需要先构建）" >&2; exit 2; }

# 配置文件：从 example 派生，只改「会碰到外部世界」的几项。
# 不用手写一份最小的 —— 那样每次 example 加字段，测试配置就悄悄落后了。
python3 - "$ROOT/config.example.yml" "$W/config.yaml" "$PORT" "$SMTP_PORT" "$W" <<'PY'
import re, sys
src, dst, port, smtp_port, w = sys.argv[1:6]
# 路径一律转成正斜杠再写进 YAML。Windows 的 C:\Users\... 放进双引号标量里，
# \U 是**非法转义**，YAML 直接解析失败 —— 而框架解析失败的表现是「静默用默认值」，
# 于是你会看到它去连 3306 的 MySQL，而不是报「配置有问题」。
w = w.replace('\\', '/')
s = open(src, encoding='utf-8').read().replace('\r\n', '\n')

def sub(pattern, repl, text, what):
    # 用 lambda 而不是字符串做替换：替换串里的反斜杠会被当成转义，
    # 而 Windows 临时路径是 `C:\Users\...`，`\U` 直接抛 bad escape。
    out, n = re.subn(pattern, lambda m: repl, text, count=1, flags=re.M)
    if n != 1:
        raise SystemExit(f'配置改写失败：{what}（模式 {pattern!r} 未命中或多命中）')
    return out

s = sub(r'^  port: 18081$', f'  port: {port}', s, 'server.port')
s = sub(r'^  dsn: "data/landc_user_manager\.db"$',
        f'  dsn: "{w}/data/lum.db"', s, 'database.dsn')
s = sub(r'^  smtp_host: ".*"$', '  smtp_host: "127.0.0.1"', s, 'email.smtp_host')
s = sub(r'^  smtp_port: \d+$', f'  smtp_port: {smtp_port}', s, 'email.smtp_port')
s = sub(r'^  username: ".*"$', '  username: "e2e"', s, 'email.username')
s = sub(r'^  password: ".*"$', '  password: "e2e"', s, 'email.password')
s = sub(r'^  from: ".*"$', '  from: "noreply@e2e.local"', s, 'email.from')
s = sub(r'^  outputPath: ".*"$', f'  outputPath: "{w}/logs"', s, 'logger.outputPath')
# 验证码发送间隔归零：本脚本在几十秒里要发 3 次码（注册 / 重置 / 重新注册），
# 而默认间隔是 60 秒。这是**配置项**不是代码旁路 —— 限流本身另有单测。
s = sub(r'^  verify_code_interval: \d+.*$', '  verify_code_interval: 0', s, 'rate_limit.verify_code_interval')
open(dst, 'w', encoding='utf-8', newline='\n').write(s)
PY
[ -f "$W/config.yaml" ] || { echo "配置生成失败" >&2; exit 2; }

# ---------------------------------------------------------------- 起服务

echo "起假 SMTP（端口 $SMTP_PORT）与 LUM（端口 $PORT）…"
python3 "$ROOT/tooling/fake-smtp.py" --port "$SMTP_PORT" --out "$INBOX" --ready "$W/smtp.ready" \
  >"$W/smtp.log" 2>&1 &
SMTP_PID=$!
for _ in $(seq 1 100); do [ -f "$W/smtp.ready" ] && break; sleep 0.05; done

( cd "$W" && "$LUM" >"$W/lum.log" 2>&1 ) &
LUM_PID=$!

API="http://127.0.0.1:$PORT"
up=0
for _ in $(seq 1 90); do
  if curl -fsS --max-time 1 "$API/health" >/dev/null 2>&1; then up=1; break; fi
  sleep 0.1
done
if [ "$up" != 1 ]; then
  echo "LUM 没起来，日志尾部：" >&2
  tail -20 "$W/lum.log" >&2
  exit 2
fi

post() { # 路径 JSON [token]
  if [ -n "${3:-}" ]; then
    curl -sS --max-time 10 -H 'Content-Type: application/json' -H "Authorization: Bearer $3" \
      -X POST "$API$1" -d "$2"
  else
    curl -sS --max-time 10 -H 'Content-Type: application/json' -X POST "$API$1" -d "$2"
  fi
}
status() { # 路径 JSON [token] → HTTP 状态码
  if [ -n "${3:-}" ]; then
    curl -sS --max-time 10 -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' \
      -H "Authorization: Bearer $3" -X POST "$API$1" -d "$2"
  else
    curl -sS --max-time 10 -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' \
      -X POST "$API$1" -d "$2"
  fi
}

# 从收件箱里取最新一封邮件的正文，抽出 6 位验证码。
# 必须解码 MIME：正文是中文，客户端会按 quoted-printable 或 base64 编码，
# 直接 grep 原文在两种编码下都取不到。
take_code() {
  python3 - "$INBOX" <<'PY'
import email, glob, os, re, sys, time
inbox = sys.argv[1]
deadline = time.time() + 10
while time.time() < deadline:
    files = sorted(glob.glob(os.path.join(inbox, '*.eml')))
    if files:
        raw = open(files[-1], 'rb').read()
        msg = email.message_from_bytes(raw)
        text = ''
        if msg.is_multipart():
            for part in msg.walk():
                payload = part.get_payload(decode=True)
                if not payload:
                    continue
                text += payload.decode(part.get_content_charset() or 'utf-8', 'replace')
        else:
            payload = msg.get_payload(decode=True) or b''
            text = payload.decode(msg.get_content_charset() or 'utf-8', 'replace')
        m = re.search(r'(?<!\d)(\d{6})(?!\d)', text)
        if m:
            print(m.group(1))
            raise SystemExit
        raise SystemExit('邮件里没有 6 位验证码：' + text[:200])
    time.sleep(0.1)
raise SystemExit('10 秒内没有收到邮件')
PY
}

emails_in_inbox() {
  python3 -c "import glob,sys;print(len(glob.glob(sys.argv[1]+'/*.eml')))" "$INBOX"
}

# ---------------------------------------------------------------- 流程

EMAIL="e2e-$(date +%s)-$RANDOM@example.com"
PASSWORD="Passw0rd!e2e"
NEW_PASSWORD="NewPassw0rd!e2e"
FP="e2e-fingerprint"

echo
echo "1) 注册（验证码走真实 SMTP）"
post /api/common/send-verify-code \
  "{\"identifier\":\"$EMAIL\",\"verifyType\":\"EMAIL\",\"action\":\"register\"}" >"$W/r1.json"
check "发送注册验证码 → code=0" "$OK_CODE" "$(jget "d['code']" <"$W/r1.json")"
check "假 SMTP 收到了邮件" "1" "$(emails_in_inbox)"
CODE="$(take_code)"
check "从邮件正文里取到 6 位验证码" "6" "${#CODE}"

REG="$(post /api/user/register \
  "{\"identifier\":\"$EMAIL\",\"password\":\"$PASSWORD\",\"verifyCode\":\"$CODE\",\"authType\":\"VERIFY_CODE\",\"verifyType\":\"EMAIL\",\"ip\":\"127.0.0.1\",\"deviceFingerprint\":\"$FP\",\"userAgent\":\"e2e-account\"}")"
printf '%s' "$REG" >"$W/reg.json"
check "注册成功 → code=0" "$OK_CODE" "$(jget "d['code']" <"$W/reg.json")"
TOKEN="$(jget "d['data']['token']" <"$W/reg.json")"
check "注册直接返回可用令牌" "yes" "$([ -n "$TOKEN" ] && echo yes || echo no)"

echo
echo "2) 登录"
LOGIN="$(post /api/user/login \
  "{\"identifier\":\"$EMAIL\",\"verifyCode\":\"$PASSWORD\",\"authType\":\"PASSWORD\",\"verifyType\":\"EMAIL\",\"ip\":\"127.0.0.1\",\"deviceFingerprint\":\"$FP\",\"userAgent\":\"e2e-account\"}")"
printf '%s' "$LOGIN" >"$W/login.json"
check "密码登录 → code=0" "$OK_CODE" "$(jget "d['code']" <"$W/login.json")"
TOKEN="$(jget "d['data']['token']" <"$W/login.json")"

echo
echo "3) 忘记密码（走同一封真实邮件）"
post /api/common/send-verify-code \
  "{\"identifier\":\"$EMAIL\",\"verifyType\":\"EMAIL\",\"action\":\"reset\"}" >"$W/r2.json"
check "发送重置验证码 → code=0" "$OK_CODE" "$(jget "d['code']" <"$W/r2.json")"
check "第二封邮件也到了" "2" "$(emails_in_inbox)"
RESET_CODE="$(take_code)"
check "重置验证码与注册码不是同一个" "yes" \
  "$([ "$RESET_CODE" != "$CODE" ] && echo yes || echo no)"

RST="$(post /api/user/reset-password \
  "{\"email\":\"$EMAIL\",\"verifyCode\":\"$RESET_CODE\",\"newPassword\":\"$NEW_PASSWORD\"}")"
printf '%s' "$RST" >"$W/reset.json"
check "重置密码 → code=0" "$OK_CODE" "$(jget "d['code']" <"$W/reset.json")"

check "旧密码已失效" "$(status /api/user/login \
  "{\"identifier\":\"$EMAIL\",\"verifyCode\":\"$PASSWORD\",\"authType\":\"PASSWORD\",\"verifyType\":\"EMAIL\",\"ip\":\"127.0.0.1\",\"deviceFingerprint\":\"$FP\",\"userAgent\":\"e2e-account\"}")" "401"
LOGIN2="$(post /api/user/login \
  "{\"identifier\":\"$EMAIL\",\"verifyCode\":\"$NEW_PASSWORD\",\"authType\":\"PASSWORD\",\"verifyType\":\"EMAIL\",\"ip\":\"127.0.0.1\",\"deviceFingerprint\":\"$FP\",\"userAgent\":\"e2e-account\"}")"
check "新密码能登录 → code=0" "$OK_CODE" "$(printf '%s' "$LOGIN2" | jget "d['code']")"
TOKEN="$(printf '%s' "$LOGIN2" | jget "d['data']['token']")"

echo
echo "4) 注销（要密码，且不可逆）"
check "不带令牌 → 401" "401" \
  "$(status /api/user/deactivate "{\"password\":\"$NEW_PASSWORD\"}")"
check "密码错 → 401（不能凭一张令牌毁掉账号）" "401" \
  "$(status /api/user/deactivate '{"password":"wrong-password"}' "$TOKEN")"
DEACT="$(post /api/user/deactivate "{\"password\":\"$NEW_PASSWORD\"}" "$TOKEN")"
check "带令牌 + 正确密码 → 注销成功" "True" "$(printf '%s' "$DEACT" | jget "d['data']['success']")"

echo
echo "5) 注销之后"
check "旧凭据登录 → 401（「已注销」与「从没存在过」同形，防枚举）" "401" \
  "$(status /api/user/login \
    "{\"identifier\":\"$EMAIL\",\"verifyCode\":\"$NEW_PASSWORD\",\"authType\":\"PASSWORD\",\"verifyType\":\"EMAIL\",\"ip\":\"127.0.0.1\",\"deviceFingerprint\":\"$FP\",\"userAgent\":\"e2e-account\"}")"

# 标识符让出：同名（同邮箱）可以重新注册。这条是「注销」和「禁用」的分水岭 ——
# 只把 Status 改成 2、邮箱还占着，用户就永远拿不回自己的邮箱。
post /api/common/send-verify-code \
  "{\"identifier\":\"$EMAIL\",\"verifyType\":\"EMAIL\",\"action\":\"register\"}" >"$W/r3.json"
AGAIN_CODE="$(take_code 2>/dev/null || echo "")"
if [ -n "$AGAIN_CODE" ]; then
  AGAIN="$(post /api/user/register \
    "{\"identifier\":\"$EMAIL\",\"password\":\"$PASSWORD\",\"verifyCode\":\"$AGAIN_CODE\",\"authType\":\"VERIFY_CODE\",\"verifyType\":\"EMAIL\",\"ip\":\"127.0.0.1\",\"deviceFingerprint\":\"$FP\",\"userAgent\":\"e2e-account\"}")"
  check "同一个邮箱可以重新注册（标识符已让出）" "$OK_CODE" "$(printf '%s' "$AGAIN" | jget "d['code']")"
else
  check "同一个邮箱可以重新注册（标识符已让出）" "取到验证码" "没收到邮件"
fi

echo
echo "---- 汇总 ----"
printf '  通过 %d，失败 %d\n' "$OK" "$BAD"
if [ "$BAD" -gt 0 ]; then
  echo "LUM 日志尾部："
  tail -20 "$W/lum.log"
  exit 1
fi
printf '  注意：本脚本只覆盖账号生命周期。数据导出由 LandcNote 的 cli-contract 第 15 组覆盖，\n'
printf '        两者目前是两段而非一条链 —— 数据平面还没有按账号隔离（见 03-now 的洞表）。\n'
exit 0
