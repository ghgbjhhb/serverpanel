#!/usr/bin/env python3
"""本地一键构建 Master/Linux 发布包，并调用面板 /api/v1/settings/upgrade 在线升级。

仅使用 Python 3 标准库；构建阶段调用 npm / go。跨平台（Windows / Linux / macOS）。

示例：
    python3 scripts/release_upgrade.py --url https://server.example.com --version 0.9.1 \
        --username admin --password '***'
    python3 scripts/release_upgrade.py --url https://server.example.com --token '<JWT>' --insecure
    python3 scripts/release_upgrade.py --package-only --out ./release/panel.tar.gz
"""

from __future__ import annotations

import argparse
import base64
import errno
import getpass
import gzip
import hashlib
import http.client
import json
import os
import re
import ssl
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any, BinaryIO

MAX_PACKAGE = 64 << 20
MAX_EXPANDED = 256 << 20
# 与 internal/master/panel_upgrade.go 的终态保持一致。
TERMINAL_PHASES = {"completed", "rolled_back", "failed", "needs_attention"}
# 服务端 upgradeBusy() / migrationInProgress() 拒绝上传的阶段。
BUSY_PHASES = {
    "preparing", "restarting", "rolling_back", "needs_attention",
    "waiting_dns", "transferring", "activating",
}
VERSION_RE = re.compile(r"const\s+MasterVersion\s*=\s*\"([^\"]+)\"")
STRICT_VERSION_RE = re.compile(r"^\d{1,6}\.\d{1,6}\.\d{1,6}$")
# 只有这类传输层错误才视为“重启瞬间短暂断连”，其他（DNS/证书/拒绝）直接失败。
RETRYABLE_ERRNOS = {
    errno.ECONNRESET, errno.ECONNREFUSED, errno.ETIMEDOUT,
    errno.EHOSTUNREACH, errno.ENETUNREACH, errno.EPIPE,
    getattr(errno, "ENETRESET", 10054),
}


class PanelError(Exception):
    """接口返回的确定性错误（4xx/业务校验失败）。"""

    def __init__(self, message: str, status_code: int | None = None, payload: Any = None):
        super().__init__(message)
        self.status_code = status_code
        self.payload = payload


class NetworkError(Exception):
    """连接中断、超时等可重试错误。"""


class HashingWriter:
    """把写入的字节同时送进 SHA256，避免二次读盘。"""

    def __init__(self, fp: BinaryIO, digest: "hashlib._Hash"):
        self.fp = fp
        self.digest = digest

    def write(self, data: bytes) -> int:
        self.digest.update(data)
        return self.fp.write(data)

    def writable(self) -> bool:
        return True

    def flush(self) -> None:
        self.fp.flush()

    def tell(self) -> int:
        return self.fp.tell()


def say(message: str) -> None:
    print(message, flush=True)


def repo_root() -> Path:
    return Path(__file__).resolve().parent.parent


def read_master_version(root: Path) -> str:
    source = (root / "internal" / "master" / "version.go").read_text(encoding="utf-8")
    match = VERSION_RE.search(source)
    if not match:
        raise PanelError("无法从 internal/master/version.go 读取 MasterVersion，请用 --version 指定")
    return match.group(1)


def version_tuple(value: str) -> tuple[int, int, int]:
    if not isinstance(value, str) or not STRICT_VERSION_RE.match(value.strip()):
        raise ValueError(f"非法版本号: {value!r}（必须是 x.y.z 三段数字）")
    return tuple(int(part) for part in value.strip().split("."))  # type: ignore[return-value]


def validate_version(value: str) -> None:
    version_tuple(value)
    # Go 侧还有 len(version) > 32 的限制。
    if len(value) > 32:
        raise PanelError("版本号超过 32 字符，服务端会拒绝")


def run_command(cmd: list[str], cwd: Path, env: dict[str, str] | None = None) -> None:
    say("  $ " + " ".join(cmd) + f"   (cwd={cwd})")
    try:
        subprocess.run(cmd, cwd=str(cwd), env=env, check=True)
    except FileNotFoundError as exc:
        raise PanelError(f"找不到命令 {cmd[0]!r}，请确认已安装并加入 PATH") from exc
    except subprocess.CalledProcessError as exc:
        raise PanelError(f"命令失败（退出码 {exc.returncode}）：{' '.join(cmd)}") from exc


def build_release(root: Path, version: str, arch: str, workdir: Path) -> Path:
    """构建前端与 Linux Master，返回 master 二进制路径。"""
    npm = "npm.cmd" if os.name == "nt" else "npm"
    say("[1/4] 构建前端：npm run build")
    run_command([npm, "run", "build"], cwd=root / "web")

    master = workdir / "master"
    say(f"[2/4] 构建 Linux Master：GOOS=linux GOARCH={arch} CGO_ENABLED=0")
    env = os.environ.copy()
    env.update({"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": arch})
    run_command(
        ["go", "build", "-trimpath", "-ldflags", f"-s -w -X main.version=v{version}",
         "-o", str(master), "./cmd/master"],
        cwd=root,
        env=env,
    )
    if not master.is_file() or master.stat().st_size == 0:
        raise PanelError("go build 未生成有效的 master 二进制")
    return master


def existing_master(root: Path, arch: str) -> Path:
    """--skip-build 时复用已有的 Linux Master 二进制。"""
    candidates = [
        root / "master",
        root / f"master-linux-{arch}",
        root / "release" / "master",
        root / "release" / f"master-linux-{arch}",
    ]
    for candidate in candidates:
        if candidate.is_file() and candidate.stat().st_size > 0:
            say(f"  复用已有二进制：{candidate}")
            return candidate
    raise PanelError(
        "--skip-build 未找到可用的 master 二进制；请将 Linux 二进制放在 "
        "仓库根目录（master 或 master-linux-<arch>）或 release/ 下"
    )


def make_tar_gz(master: Path, dist_dir: Path, out_path: Path) -> tuple[str, int]:
    """用 Python tarfile 生成标准 tar.gz，固定 POSIX 路径与 0755/0644 权限。"""
    if not (dist_dir / "index.html").is_file():
        raise PanelError(f"前端产物缺少 dist/index.html：{dist_dir}")

    out_path.parent.mkdir(parents=True, exist_ok=True)
    digest = hashlib.sha256()
    fd, tmp_name = tempfile.mkstemp(prefix=".panel-upgrade-", suffix=".tar.gz", dir=str(out_path.parent))
    os.close(fd)
    tmp_path = Path(tmp_name)
    expanded = 0

    def meta(ti: tarfile.TarInfo, mode: int, size: int = 0) -> tarfile.TarInfo:
        ti.mode = mode
        ti.uid = 0
        ti.gid = 0
        ti.uname = ""
        ti.gname = ""
        ti.mtime = 0
        ti.size = size
        return ti

    try:
        with tmp_path.open("wb") as raw:
            hasher = HashingWriter(raw, digest)
            # filename="" 避免把本机临时文件名写进 gzip 头；mtime=0 保证可复现。
            with gzip.GzipFile(filename="", mode="wb", compresslevel=9, fileobj=hasher, mtime=0) as gz:
                with tarfile.open(fileobj=gz, mode="w", format=tarfile.PAX_FORMAT) as tf:
                    # Go 侧允许 "./" 根条目并直接跳过；它的存在让 tar 工具列出时更自然。
                    tf.addfile(meta(tarfile.TarInfo("./"), 0o755, 0), None)

                    master_size = master.stat().st_size
                    expanded += master_size
                    if expanded > MAX_EXPANDED - 4096:
                        raise PanelError("发布包解压后超过 256 MiB")
                    ti = meta(tarfile.TarInfo("./master"), 0o755, master_size)
                    ti.type = tarfile.REGTYPE
                    with master.open("rb") as src:
                        tf.addfile(ti, src)

                    tf.addfile(meta(tarfile.TarInfo("./dist/"), 0o755), None)
                    for current, dirs, files in os.walk(dist_dir, followlinks=False):
                        dirs.sort()
                        files.sort()
                        rel_dir = Path(current).relative_to(dist_dir).as_posix()
                        for name in dirs:
                            item = Path(current) / name
                            if not item.is_dir() or item.is_symlink():
                                continue
                            rel = f"{rel_dir}/{name}" if rel_dir != "." else name
                            tf.addfile(meta(tarfile.TarInfo(f"./dist/{rel}/"), 0o755), None)
                        for name in files:
                            item = Path(current) / name
                            if not item.is_file():
                                continue  # 跳过 FIFO / 设备 / 悬空链接等非常规文件
                            rel = f"{rel_dir}/{name}" if rel_dir != "." else name
                            size = item.stat().st_size
                            expanded += size
                            if expanded > MAX_EXPANDED - 4096:
                                raise PanelError("发布包解压后超过 256 MiB")
                            ti = meta(tarfile.TarInfo(f"./dist/{rel}"), 0o644, size)
                            ti.type = tarfile.REGTYPE
                            with item.open("rb") as src:
                                tf.addfile(ti, src)

        size = tmp_path.stat().st_size
        if size > MAX_PACKAGE:
            raise PanelError(f"发布包 {size} 字节超过服务端 64 MiB 上限")
        os.replace(tmp_path, out_path)
    finally:
        if tmp_path.exists():
            tmp_path.unlink()

    return digest.hexdigest(), size


class PanelClient:
    """极简 JSON HTTP 客户端，支持可选跳过 TLS 校验。"""

    def __init__(self, base_url: str, token: str = "", insecure: bool = False):
        base = base_url.strip().rstrip("/")
        if not re.match(r"^https?://", base, re.I):
            base = "https://" + base
        self.base = base
        self.token = token
        handlers: list[Any] = []
        if insecure:
            ctx = ssl._create_unverified_context()
            handlers.append(urllib.request.HTTPSHandler(context=ctx))
        self.opener = urllib.request.build_opener(*handlers)

    def request(
        self,
        method: str,
        path: str,
        *,
        body: bytes | None = None,
        headers: dict[str, str] | None = None,
        timeout: float = 60,
    ) -> Any:
        final_headers = {
            "Accept": "application/json",
            "User-Agent": "panel-release-upgrade/1.0",
        }
        if self.token:
            final_headers["Authorization"] = "Bearer " + self.token
        if headers:
            final_headers.update(headers)
        req = urllib.request.Request(self.base + path, data=body, headers=final_headers, method=method)
        try:
            with self.opener.open(req, timeout=timeout) as resp:
                status = int(resp.status)
                raw = resp.read()
        except urllib.error.HTTPError as exc:
            status = int(exc.code)
            raw = exc.read()
        except (urllib.error.URLError, http.client.HTTPException, OSError) as exc:
            reason = getattr(exc, "reason", exc)
            if isinstance(reason, OSError) and reason.errno in RETRYABLE_ERRNOS:
                raise NetworkError(f"{method} {path} 网络错误: {exc}") from exc
            raise PanelError(f"{method} {path} 连接失败: {exc}") from exc

        text = raw.decode("utf-8", "replace")
        try:
            data = json.loads(text) if text else None
        except json.JSONDecodeError:
            data = None
        if status >= 400:
            message = data.get("error") if isinstance(data, dict) else text[:300]
            raise PanelError(f"HTTP {status} {method} {path}: {message}", status, data)
        return data


def get_with_retry(client: PanelClient, path: str, attempts: int = 3) -> Any:
    last: Exception | None = None
    for i in range(attempts):
        try:
            return client.request("GET", path, timeout=20)
        except NetworkError as exc:
            last = exc
            if i + 1 < attempts:
                time.sleep(1.0 * (i + 1))
    assert last is not None
    raise last


def prompt(message: str, secret: bool = False) -> str:
    if not sys.stdin.isatty():
        raise PanelError(f"需要交互输入（{message}），但当前没有 TTY；请改用 --token / --password 或环境变量")
    return getpass.getpass(message) if secret else input(message).strip()


def fetch_captcha(client: PanelClient) -> tuple[str, str]:
    """成功后返回 captcha_id 与可查看的 SVG 路径（失败返回浏览地址）。"""
    data = client.request("GET", "/api/v1/captcha", timeout=20)
    if not isinstance(data, dict):
        raise PanelError("验证码接口返回异常")
    uri = str(data.get("svg", ""))
    if uri.startswith("data:image/svg+xml;base64,"):
        try:
            svg = base64.b64decode(uri.split(",", 1)[1])
            fd, name = tempfile.mkstemp(prefix="panel-captcha-", suffix=".svg")
            with os.fdopen(fd, "wb") as fp:
                fp.write(svg)
            return str(data.get("id", "")), name
        except (ValueError, OSError):
            pass
    return str(data.get("id", "")), client.base + "/api/v1/captcha"


def login(client: PanelClient, username: str, password: str) -> str:
    otp = ""
    captcha_id = ""
    captcha = ""
    for _ in range(6):
        payload: dict[str, str] = {"username": username, "password": password, "otp": otp}
        if captcha_id:
            payload["captcha_id"] = captcha_id
            payload["captcha"] = captcha
        try:
            data = client.request(
                "POST", "/api/v1/login",
                body=json.dumps(payload).encode("utf-8"),
                headers={"Content-Type": "application/json"},
                timeout=30,
            )
        except PanelError as exc:
            info = exc.payload if isinstance(exc.payload, dict) else {}
            error = str(info.get("error", ""))
            if info.get("mfa_required") or "verification code required" in error.lower():
                otp = prompt("账号启用了两步验证，请输入 TOTP 动态码（或 32 位恢复码）: ")
                captcha_id, captcha = "", ""
                continue
            if info.get("code") == "captcha_required" or "captcha required" in error.lower():
                captcha_id, where = fetch_captcha(client)
                say(f"  需要图片验证码：打开 {where} 查看（SVG 已保存）")
                captcha = prompt("请输入验证码: ")
                continue
            if "verification code" in error.lower() and otp:
                otp = prompt("验证码错误，请重新输入 TOTP 动态码或恢复码: ")
                continue
            raise
        token = data.get("token") if isinstance(data, dict) else None
        if not token:
            raise PanelError("登录响应缺少 token")
        client.token = token
        say("  登录成功")
        return str(token)
    raise PanelError("登录尝试次数过多，请稍后重试")


def resolve_credentials(args: argparse.Namespace) -> tuple[str, str]:
    username = args.username or os.environ.get("PANEL_USER", "")
    password = args.password or os.environ.get("PANEL_PASS", "")
    if not username:
        username = prompt("面板用户名: ")
    if not password:
        password = prompt("面板密码: ", secret=True)
    if not username or not password:
        raise PanelError("用户名或密码为空")
    return username, password


def precheck(client: PanelClient, version: str) -> None:
    say("[3/4] 连接面板并检查升级能力 ...")
    data = get_with_retry(client, "/api/v1/settings/upgrade")
    if not isinstance(data, dict):
        raise PanelError("状态接口返回异常")
    if not data.get("supported"):
        raise PanelError("目标面板不支持在线升级：仅支持 /opt/server-panel 下的 Linux systemd Master")
    current = str(data.get("current_version", ""))
    try:
        current_tuple = version_tuple(current)
    except ValueError as exc:
        raise PanelError(f"无法比较目标版本与面板当前版本 {current!r}: {exc}") from exc
    target_tuple = version_tuple(version)
    if target_tuple <= current_tuple:
        raise PanelError(f"目标版本 v{version} 必须严格高于面板当前版本 v{current}")
    status = data.get("status") or {}
    phase = str(status.get("phase", ""))
    if phase in BUSY_PHASES:
        raise PanelError(f"面板已有升级/迁移任务进行中（phase={phase}）：{status.get('message', '')}")
    say(f"  当前版本 v{current}，目标版本 v{version}，支持在线升级")


def try_status(client: PanelClient) -> Any:
    try:
        return get_with_retry(client, "/api/v1/settings/upgrade", attempts=2)
    except (NetworkError, PanelError):
        return None


def phase_of(data: Any) -> str:
    if isinstance(data, dict):
        return str((data.get("status") or {}).get("phase", "") or "(idle)")
    return "(idle)"


def upload_package(client: PanelClient, version: str, sha256: str, package: Path) -> Any:
    say(f"[4/4] 上传发布包 {package.name}（{package.stat().st_size} 字节）...")
    body = package.read_bytes()
    headers = {
        "Content-Type": "application/gzip",
        "X-Panel-Version": version,
        "X-Archive-SHA256": sha256,
    }
    last: Exception | None = None
    for attempt in range(1, 4):
        try:
            data = client.request(
                "POST", "/api/v1/settings/upgrade",
                body=body, headers=headers, timeout=300,
            )
            say(f"  已受理（phase={phase_of(data)}）")
            return data
        except PanelError as exc:
            # 网络闪断后重传可能撞上“已有任务”，此时确认服务端已受理即可。
            if exc.status_code == 409:
                status = try_status(client)
                if status and phase_of(status) in BUSY_PHASES:
                    say(f"  服务端已受理本次升级（phase={phase_of(status)}），转为轮询")
                    return status
            raise
        except NetworkError as exc:
            last = exc
            say(f"  上传连接中断（{attempt}/3）：{exc}")
            if attempt < 3:
                time.sleep(2 * attempt)
                status = try_status(client)
                if status and phase_of(status) in BUSY_PHASES:
                    say(f"  服务端已受理本次升级（phase={phase_of(status)}），转为轮询")
                    return status
    assert last is not None
    raise last


def poll_until_terminal(client: PanelClient, timeout: float, reauth: Any = None) -> dict[str, Any]:
    say(f"  每 2 秒轮询升级状态（最长 {int(timeout)} 秒，重启瞬间的连接失败会自动重试）")
    deadline = time.monotonic() + timeout
    last_phase = ""
    failures = 0
    while True:
        try:
            data = get_with_retry(client, "/api/v1/settings/upgrade", attempts=3)
            failures = 0
        except PanelError as exc:
            if exc.status_code == 401 and reauth is not None:
                say("  登录态失效，重新登录 ...")
                reauth()
                continue
            failures += 1
            say(f"  轮询失败（{failures}）：{exc}")
            data = None
        except NetworkError as exc:
            failures += 1
            say(f"  轮询暂时不可用（{failures}）：{exc}")
            data = None

        if isinstance(data, dict):
            status = data.get("status") or {}
            phase = str(status.get("phase", "") or "(idle)")
            message = str(status.get("message", ""))
            if phase != last_phase:
                say(f"  [{time.strftime('%H:%M:%S')}] phase={phase} message={message}")
                last_phase = phase
            if phase in TERMINAL_PHASES:
                return {"phase": phase, "message": message, "status": status, "data": data}

        if time.monotonic() >= deadline:
            raise PanelError("轮询超时：升级未在规定时间内进入终态")
        time.sleep(2)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="本地构建 Linux Master 在线升级包并发布到面板 /api/v1/settings/upgrade",
    )
    parser.add_argument("--url", help="面板地址，例如 https://server.example.com")
    parser.add_argument("--version", help="目标 x.y.z，默认读取 internal/master/version.go 的 MasterVersion")
    parser.add_argument("--arch", choices=("amd64", "arm64"), default="amd64", help="目标 Master 架构（默认 amd64）")
    parser.add_argument("--token", help="已有 JWT，提供后跳过登录")
    parser.add_argument("--username", help="面板用户名（默认取环境变量 PANEL_USER）")
    parser.add_argument("--password", help="面板密码（默认取环境变量 PANEL_PASS；缺省时交互输入）")
    parser.add_argument("--skip-build", action="store_true", help="跳过 npm/go 构建，复用本地已有的 master 二进制与 web/dist")
    parser.add_argument("--package-only", action="store_true", help="只打包到 --out 指定路径，不上传；打印路径与 SHA256")
    parser.add_argument("--out", help="tar.gz 输出路径（默认 release/panel-upgrade-v<ver>-linux-<arch>.tar.gz）")
    parser.add_argument("--insecure", action="store_true", help="跳过 TLS 证书校验（仅用于自签证书开发场景）")
    parser.add_argument("--poll-timeout", type=float, default=900, help="轮询终态的最长秒数（默认 900）")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    root = repo_root()
    try:
        version = args.version or read_master_version(root)
        validate_version(version)

        if not args.package_only and not args.url:
            raise PanelError("上传模式必须提供 --url（或使用 --package-only 仅打包）")
        if args.package_only and args.url:
            say("提示：--package-only 已指定，不会连接面板")

        out_path = Path(args.out).expanduser().resolve() if args.out else (
            root / "release" / f"panel-upgrade-v{version}-linux-{args.arch}.tar.gz"
        )
        say(f"目标版本: v{version}  架构: {args.arch}  仓库: {root}")

        with tempfile.TemporaryDirectory(prefix="panel-release-") as tmp:
            if args.skip_build:
                say("[1/4] 跳过构建（--skip-build）")
                master = existing_master(root, args.arch)
            else:
                master = build_release(root, version, args.arch, Path(tmp))

            say("[2/4] 打包 .tar.gz（POSIX 路径 / LF 边界 / 固定权限）")
            sha256, size = make_tar_gz(master, root / "web" / "dist", out_path)
            say(f"  发布包: {out_path}")
            say(f"  SHA256: {sha256}")
            say(f"  大小: {size / 1048576:.2f} MiB")

        if args.package_only:
            say("打包完成，未执行上传。")
            return 0

        client = PanelClient(args.url, args.token or "", args.insecure)
        if not client.token:
            username, password = resolve_credentials(args)
            # 登录凭据用可变容器保存，避免闭包里重新绑定外层局部变量。
            credentials: list[str] = [username, password]

            def reauth() -> None:
                login(client, credentials[0], credentials[1])

            reauth()
        else:
            reauth = None

        precheck(client, version)
        upload_package(client, version, sha256, out_path)
        result = poll_until_terminal(client, args.poll_timeout, reauth)

        phase = result["phase"]
        message = result["message"]
        if phase == "completed":
            say(f"✅ 在线升级完成：v{version}（{message}）")
            return 0
        say(f"❌ 升级未成功：phase={phase}，message={message}")
        return 1

    except KeyboardInterrupt:
        say("已中断")
        return 130
    except (PanelError, NetworkError, ValueError, OSError, AssertionError) as exc:
        say(f"错误：{exc}")
        return 1


if __name__ == "__main__":
    sys.exit(main())
