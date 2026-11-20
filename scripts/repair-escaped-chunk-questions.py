#!/usr/bin/env python3
"""修复 chunk metadata 里被 JSON 转义污染的生成问题（存量数据）。

背景：某些入库批次里，模型把「生成问题」按 JSON 字符串体返回（非 ASCII 转义，
形如 反斜杠+u+四位十六进制），逐行解析器不做 JSON 解码，转义原样进入
chunk.metadata，再经一次 json.Marshal 落库变成双层转义。结果：前端显示转义串，
且这批问题作为召回别名进了向量库。

代码侧已在问题生成处加 decodeLLMJSONEscapes 兜底，本脚本修存量。

用法：依赖 psql，走标准 libpq 环境变量（PGHOST/PGPORT/PGUSER/PGPASSWORD/
PGDATABASE）。默认演练，加 --apply 才写库；写库前自动备份，可用
--restore-from <file> 回滚。
"""

import argparse
import json
import re
import subprocess
import time

BACKSLASH = chr(92)
ESCAPE = re.compile(re.escape(BACKSLASH) + "u([0-9a-fA-F]{4})")


def decode_escapes(text):
    """把 unicode 转义还原成字符；其它内容原样返回。

    只处理 unicode 转义序列：问题文本里可能有 Windows 路径或正则，
    动别的会引入新的损坏。
    """
    if BACKSLASH + "u" not in text:
        return text
    return ESCAPE.sub(lambda m: chr(int(m.group(1), 16)), text)


def psql(sql):
    cmd = ["psql", "-tA", "-v", "ON_ERROR_STOP=1", "-c", sql]
    proc = subprocess.run(cmd, capture_output=True, text=True)
    return proc.stdout.strip(), proc.stderr.strip()


def affected_chunks():
    """返回 [(chunk_id, metadata_text), ...]：metadata 里带转义序列的 chunk。"""
    like_pat = "%" + BACKSLASH + BACKSLASH + "u%"
    sql = ("select id, metadata::text from chunks "
           "where metadata is not null and metadata::text like '" + like_pat + "'")
    out, err = psql(sql)
    if err:
        raise SystemExit("查询失败: " + err)
    rows = []
    for line in out.split(chr(10)):
        if not line.strip():
            continue
        cid, raw = line.split("|", 1)
        rows.append((cid, raw))
    return rows


def fix_metadata(meta_text):
    """返回 (修好的 metadata dict, 是否有改动)。"""
    meta = json.loads(meta_text)
    changed = False
    for q in meta.get("generated_questions", []):
        fixed = decode_escapes(q.get("question", ""))
        if fixed != q.get("question"):
            q["question"] = fixed
            changed = True
    return meta, changed


def apply_fix(cid, meta):
    payload = json.dumps(meta, ensure_ascii=False).replace("'", "''")
    sql = ("update chunks set metadata = '" + payload + "'::jsonb where id = '"
           + cid + "' returning id")
    out, err = psql(sql)
    if err:
        raise SystemExit("写库失败 " + cid + ": " + err)
    return out


def restore(path):
    """从备份文件回滚：文件每行一个 JSON（chunk_id + 原始 metadata）。"""
    with open(path, "r", encoding="utf-8") as fh:
        lines = [ln for ln in fh.read().split(chr(10)) if ln.strip()]
    for ln in lines:
        rec = json.loads(ln)
        payload = json.dumps(rec["metadata"], ensure_ascii=False).replace("'", "''")
        sql = ("update chunks set metadata = '" + payload + "'::jsonb where id = '"
               + rec["id"] + "' returning id")
        out, err = psql(sql)
        print("restore", rec["id"], "->", out or err[:120])
    print("回滚完成：", len(lines), "条")


def main():
    ap = argparse.ArgumentParser(description="修复被 JSON 转义污染的 chunk 生成问题")
    ap.add_argument("--apply", action="store_true", help="真正写库（默认只演练）")
    ap.add_argument("--backup", default="", help="备份文件路径（默认按时间戳生成）")
    ap.add_argument("--restore-from", default="", help="从备份文件回滚")
    args = ap.parse_args()

    if args.restore_from:
        restore(args.restore_from)
        return

    rows = affected_chunks()
    print("受影响的 chunk 数：", len(rows))
    if not rows:
        print("无需修复")
        return

    fixed_rows = []
    for cid, raw in rows:
        meta, changed = fix_metadata(raw)
        if not changed:
            continue
        fixed_rows.append((cid, meta, raw))

    print("真正需要改的 chunk 数：", len(fixed_rows))
    for cid, meta, raw in fixed_rows[:3]:
        first = meta["generated_questions"][0]["question"] if meta.get("generated_questions") else ""
        print("  示例", cid, "->", first[:40])

    if not args.apply:
        print("演练结束（加 --apply 才写库）")
        return

    backup = args.backup or ("chunk-question-escape-backup-" + time.strftime("%Y%m%d-%H%M%S") + ".jsonl")
    with open(backup, "w", encoding="utf-8") as fh:
        for cid, _meta, raw in fixed_rows:
            fh.write(json.dumps({"id": cid, "metadata": json.loads(raw)}, ensure_ascii=False) + chr(10))
    print("已备份到", backup)

    for cid, meta, _raw in fixed_rows:
        apply_fix(cid, meta)
        print("fixed", cid)

    print("修复完成；剩余带转义的 chunk：", len(affected_chunks()))
    print("回滚命令：python3 " + __file__ + " --restore-from " + backup)


if __name__ == "__main__":
    main()
