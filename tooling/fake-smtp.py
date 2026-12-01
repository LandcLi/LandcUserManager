#!/usr/bin/env python3
"""最小 SMTP 收件服务器 —— 只为一件事：让「忘记密码」的验证码有地方可收。

为什么自己写：`smtpd` 在 Python 3.12 已被移除，`aiosmtpd` 是外部依赖；
而这里需要的只是「AUTH PLAIN 能过 + 收下一封纯文本」，60 行够了。

为什么不用「开发模式把验证码打到日志里」这种后门：那会变成一条只在测试里
存在的路径，验的就不是用户真正走的那条。这里 LUM 走的是真实的 net/smtp
客户端、真实的 AUTH、真实的 DATA —— 端口号小一点，别的都一样。

用法：
  python3 fake-smtp.py --port 2500 --out /tmp/inbox --ready /tmp/smtp.ready
每个收到的报文写成 `NNN.eml`，`--ready` 用来给外部门信号（写完就绪文件）。
"""

import argparse
import base64
import os
import socket
import socketserver
import sys
import threading


class Handler(socketserver.StreamRequestHandler):
    def handle(self):
        self._say("220 fake-smtp ESMTP")
        while True:
            line = self.rfile.readline()
            if not line:
                return
            cmd = line.decode("utf-8", "replace").strip()
            upper = cmd.upper()

            if upper.startswith("EHLO") or upper.startswith("HELO"):
                # 必须广告 AUTH：Go 的 smtp.PlainAuth 在 Start 阶段会检查能力，
                # 没广告就根本不会发 AUTH，服务端会卡在 MAIL FROM 上。
                self._say("250-fake-smtp")
                self._say("250-AUTH PLAIN LOGIN")
                self._say("250 OK")
            elif upper.startswith("AUTH"):
                self._say("235 2.7.0 authentication succeeded")
            elif upper.startswith("MAIL FROM") or upper.startswith("RCPT TO"):
                self._say("250 OK")
            elif upper.startswith("DATA"):
                self._say("354 end with <CRLF>.<CRLF>")
                self._read_data()
            elif upper.startswith("QUIT"):
                self._say("221 bye")
                return
            elif upper.startswith("RSET") or upper.startswith("NOOP"):
                self._say("250 OK")
            else:
                self._say("250 OK")

    def _read_data(self):
        chunks = []
        while True:
            line = self.rfile.readline()
            if not line:
                break
            if line.strip() == b".":
                break
            chunks.append(line)
        raw = b"".join(chunks)
        # 计数器与锁都在 server 上：每个连接一个 Handler 实例，放 handler 上等于没有互斥。
        with self.server.lock:
            self.server.counter += 1
            name = os.path.join(self.server.out_dir, f"{self.server.counter:03d}.eml")
        with open(name, "wb") as f:
            f.write(raw)
        # 必须回一个 250：客户端在 `w.Close()` 之后会等这个应答才继续（QUIT）。
        # 少了它不会报错，只会**挂住** —— 表现为「邮件收到了，但接口超时」。
        self._say("250 2.0.0 OK queued")

    def _say(self, text):
        self.wfile.write((text + "\r\n").encode())
        self.wfile.flush()


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self, addr, out_dir):
        super().__init__(addr, Handler)
        self.out_dir = out_dir
        self.counter = 0
        self.lock = threading.Lock()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=2500)
    ap.add_argument("--out", required=True)
    ap.add_argument("--ready", default="")
    args = ap.parse_args()

    os.makedirs(args.out, exist_ok=True)
    srv = Server(("127.0.0.1", args.port), args.out)

    if args.ready:
        with open(args.ready, "w") as f:
            f.write("ready\n")
    # 就绪文件先写、再 serve_forever：调用方看到文件时端口已经 bind 完，
    # 否则「文件在但连不上」会变成脚本里最难查的那种 flake。
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        srv.server_close()


if __name__ == "__main__":
    sys.exit(main())
