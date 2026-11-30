# -*- coding: utf-8 -*-
"""下载 Anime4K GLSL shaders 到 assets/shaders/（CI 构建用）。

使用固定 commit 保证构建可复现，避免上游变动导致产物不一致。
本地开发不需要运行：shaders 不入 git，由 CI 在构建前下载。
"""
import hashlib
import os
import ssl
import sys
import urllib.request

COMMIT = "7684e9586f8dcc738af08a1cdceb024cc184f426"
BASE = f"https://raw.githubusercontent.com/bloc97/Anime4K/{COMMIT}/glsl/"

# 文件名 -> glsl/ 下的目录
SHADERS = {
    "Anime4K_AutoDownscalePre_x2.glsl": "Upscale",
    "Anime4K_AutoDownscalePre_x4.glsl": "Upscale",
    "Anime4K_Clamp_Highlights.glsl": "Restore",
    "Anime4K_Restore_CNN_M.glsl": "Restore",
    "Anime4K_Restore_CNN_S.glsl": "Restore",
    "Anime4K_Restore_CNN_Soft_M.glsl": "Restore",
    "Anime4K_Restore_CNN_Soft_S.glsl": "Restore",
    "Anime4K_Restore_CNN_Soft_VL.glsl": "Restore",
    "Anime4K_Restore_CNN_VL.glsl": "Restore",
    "Anime4K_Upscale_CNN_x2_M.glsl": "Upscale",
    "Anime4K_Upscale_CNN_x2_S.glsl": "Upscale",
    "Anime4K_Upscale_CNN_x2_VL.glsl": "Upscale",
    "Anime4K_Upscale_Denoise_CNN_x2_M.glsl": "Upscale+Denoise",
    "Anime4K_Upscale_Denoise_CNN_x2_VL.glsl": "Upscale+Denoise",
}


def main() -> int:
    project = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    target = os.path.join(project, "assets", "shaders")
    os.makedirs(target, exist_ok=True)

    ok = 0
    for name, sub in SHADERS.items():
        url = f"{BASE}{sub}/{name}"
        try:
            req = urllib.request.Request(url, headers={"User-Agent": "yakushiin-player-ci"})
            try:
                with urllib.request.urlopen(req, timeout=30) as resp:
                    raw = resp.read()
            except ssl.SSLError:
                # 某些 CI 环境 CA 不全，回退到不校验证书（仅下载公开静态资源）
                ctx = ssl.create_default_context()
                ctx.check_hostname = False
                ctx.verify_mode = ssl.CERT_NONE
                with urllib.request.urlopen(req, timeout=30, context=ctx) as resp:
                    raw = resp.read()
        except Exception as e:
            print(f"::error::download failed {name} ({url}): {type(e).__name__}: {e}")
            return 1
        # 统一 LF，避免上游 CRLF 造成本地/CI 差异
        text = raw.decode("utf-8").replace("\r\n", "\n")
        md5 = hashlib.md5(text.encode("utf-8")).hexdigest()
        with open(os.path.join(target, name), "w", encoding="utf-8", newline="\n") as f:
            f.write(text)
        print(f"OK {name} md5={md5[:12]}")
        ok += 1

    print(f"done: {ok}/{len(SHADERS)} shaders")
    return 0 if ok == len(SHADERS) else 1


if __name__ == "__main__":
    sys.exit(main())
