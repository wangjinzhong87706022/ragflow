#!/usr/bin/env python3
"""MinerU.Net 线上 API 快速验证脚本(独立于 RAGFlow 服务,直接调 mineru.net)。

用法:
    export MINERU_TOKEN=sk-xxxx   # mineru.net 官方 API Token
    python3 scripts/verify_mineru_net.py <PDF的公网URL>
    python3 scripts/verify_mineru_net.py            # 不带参数时使用内置示例 URL

流程对齐 internal/entity/models/mineru.go:
    POST /api/v4/extract/task      {url, model_version}  -> task_id
    GET  /api/v4/extract/task/{id}                       -> state / full_zip_url
    下载 full_zip_url 并解压查看 markdown
"""

import sys
import tempfile
import time
import zipfile
from pathlib import Path

import requests

BASE_URL = "https://mineru.net"
# token 从环境变量读取,不落盘(提交/分享脚本不会泄露凭据)
TOKEN = __import__("os").environ.get("MINERU_TOKEN", "")
if not TOKEN:
    sys.exit("请先设置环境变量 MINERU_TOKEN(mineru.net 官方 API Token)")
# conf/models/mineru.json 中注册的两个 OCR 模型名,可作为 model_version 传入
MODEL_VERSION = "vlm"  # 可改为 "MinerU-HTML"

HEADERS = {
    "Content-Type": "application/json",
    "Authorization": f"Bearer {TOKEN}",
}

# 不带参数时的演示文档(MinerU 官方文档中的示例 PDF)
DEFAULT_URL = "https://cdn-mineru.openxlab.org.cn/demo/example.pdf"


def submit(url: str) -> str:
    """提交解析任务,返回 task_id。对应 MinerUModel.ParseFile。"""
    resp = requests.post(
        f"{BASE_URL}/api/v4/extract/task",
        headers=HEADERS,
        json={"url": url, "model_version": MODEL_VERSION},
        timeout=30,
    )
    resp.raise_for_status()
    body = resp.json()
    # 官方响应结构: {code:0, data:{task_id}, msg}
    if body.get("code") != 0:
        raise RuntimeError(f"提交失败 code={body.get('code')} msg={body.get('msg')}")
    task_id = body["data"]["task_id"]
    print(f"[submit] task_id = {task_id}")
    return task_id


def poll(task_id: str, timeout_s: int = 300, interval: int = 5) -> dict:
    """轮询任务状态直到 done/failed。对应 pollMinerUTask。"""
    deadline = time.time() + timeout_s
    last = {}
    while time.time() < deadline:
        resp = requests.get(f"{BASE_URL}/api/v4/extract/task/{task_id}", headers=HEADERS, timeout=30)
        resp.raise_for_status()
        last = resp.json().get("data") or {}
        state = last.get("state")
        prog = last.get("extract_progress") or {}
        print(
            f"[poll] state={state}"
            + (f" ({prog.get('extracted_pages')}/{prog.get('total_pages')} pages)" if prog else "")
        )
        if state in ("done", "failed"):
            return last
        time.sleep(interval)
    raise TimeoutError(f"任务 {task_id} 在 {timeout_s}s 内未完成")


def download(task: dict) -> Path:
    """下载并解压结果 zip,返回解压目录。"""
    zip_url = task.get("full_zip_url")
    if not zip_url:
        raise RuntimeError(f"任务失败: state={task.get('state')} err={task.get('err_msg')}")
    out_dir = Path(tempfile.mkdtemp(prefix="mineru_verify_"))
    zip_path = out_dir / "result.zip"
    print(f"[download] {zip_url}")
    with requests.get(zip_url, stream=True, timeout=120) as r:
        r.raise_for_status()
        with open(zip_path, "wb") as f:
            for chunk in r.iter_content(65536):
                f.write(chunk)
    with zipfile.ZipFile(zip_path) as z:
        z.extractall(out_dir)
    zip_path.unlink()
    return out_dir


def main() -> int:
    doc_url = sys.argv[1] if len(sys.argv) > 1 else DEFAULT_URL
    print(f"[verify] 文档 URL: {doc_url}")
    print(f"[verify] model_version: {MODEL_VERSION}")

    try:
        task_id = submit(doc_url)
        task = poll(task_id)
        out_dir = download(task)
    except requests.HTTPError as e:
        # 与 Go 侧 CheckConnection 一致: 401/403 = token 无效
        code = e.response.status_code
        print(f"\n[verify] FAIL: HTTP {code} — " + ("token 无效或无权限" if code in (401, 403) else str(e)))
        return 1
    except (RuntimeError, TimeoutError) as e:
        print(f"\n[verify] FAIL: {e}")
        return 1

    print(f"\n[verify] OK — 结果已解压到: {out_dir}")
    for f in sorted(out_dir.rglob("*")):
        if f.is_file():
            print(f"  {f.relative_to(out_dir)}")
    # 打印 markdown 前 30 行预览
    mds = sorted(out_dir.rglob("*.md"))
    if mds:
        preview = mds[0].read_text(encoding="utf-8", errors="replace").splitlines()[:30]
        print(f"\n----- {mds[0].name} 前 30 行预览 -----")
        for line in preview:
            print(line)
    return 0


if __name__ == "__main__":
    sys.exit(main())
