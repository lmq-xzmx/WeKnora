#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
生成「取件」用的本地素材库索引。

背景：WeKnora 里的文档带 folder_path（知识库内部分类），但它跟本地 Markdown
素材库的实际目录结构**并不一一对应**：
  * 有些文档 folder_path 是 "01-现代文阅读专项训练/考法05-情节概括"，本地其实在
    「专项训练/附件/」下面 —— 前缀对不上
  * 有些文档 folder_path 是空的（上传时没分类），本地散在多个子目录 —— 根本拼不出来

所以纯前端按 folder_path 拼路径只能命中一部分。补一份索引：
扫描配置的根目录，把「文件名 → 绝对路径」列出来，取件时先查索引再退回报拼。

用法：
    python3 scripts/build-local-vault-index.py \
        --root "/Users/me/知识库/语文/选题/邹老师材料经验" \
        --root "/Users/me/知识库/语文/选题/邹老师材料经验/福建省中考考法全面汇总-专项训练/附件" \
        --out frontend/public/local-vault-index.json

输出（不入 git，见 .gitignore）：
    {"generated_at": "...", "roots": [...], "files": {"文件名.md": ["绝对路径", ...]}}
"""
from __future__ import annotations

import argparse
import json
import os
from datetime import datetime
from pathlib import Path

DEFAULT_ROOTS = [
    "/Users/xzmx/Downloads/知识库/语文/选题/邹老师材料经验",
    "/Users/xzmx/Downloads/知识库/语文/选题/邹老师材料经验/福建省中考考法全面汇总-专项训练/附件",
]


def scan(roots: list[str]) -> dict[str, list[str]]:
    files: dict[str, list[str]] = {}
    for root in roots:
        if not os.path.isdir(root):
            print(f"跳过不存在的根目录：{root}")
            continue
        for dirpath, dirnames, filenames in os.walk(root):
            # 跳过隐藏目录与依赖目录
            dirnames[:] = [
                d for d in dirnames
                if not d.startswith(".") and d not in {"node_modules", "__pycache__", "dist", "build"}
            ]
            for name in filenames:
                if not name.endswith(".md"):
                    continue
                files.setdefault(name, []).append(os.path.join(dirpath, name))
    return files


def main() -> int:
    ap = argparse.ArgumentParser(description="生成取件用的本地素材库索引")
    ap.add_argument("--root", action="append", dest="roots", help="要扫描的根目录（可多次）")
    ap.add_argument("--out", default="frontend/public/local-vault-index.json")
    args = ap.parse_args()

    roots = args.roots or DEFAULT_ROOTS
    files = scan(roots)
    payload = {
        "generated_at": datetime.now().astimezone().isoformat(timespec="seconds"),
        "roots": roots,
        "files": files,
    }
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(payload, ensure_ascii=False, indent=1), encoding="utf-8")
    print(f"索引已写入 {out}：{len(files)} 个文件名，{sum(len(v) for v in files.values())} 条路径")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
