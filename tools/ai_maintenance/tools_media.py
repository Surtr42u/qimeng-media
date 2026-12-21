"""媒体目录规范化辅助（供 tools_ingest_v2.py 与 tools_organize.py 复用）。

实际媒体整理与命名写入已统一收敛到 ``asset.organize`` / Go ``POST /api/v1/assets/batch-organize``；
本地命名规划算法见 ``media_naming.py``。
"""
from __future__ import annotations

import re

from . import errors

_DRIVE_PREFIX = re.compile(r"^[A-Za-z]:")


def _directory(payload: dict) -> str:
    """规范化并校验库内相对目录（与 GET /assets 的 directory 参数语义对齐）。

    OpenAPI：directory 为空串=库根，只返回该目录的直接子文件、不递归；缺省=不
    过滤；绝对路径/盘符/../逃逸/保留设备名等由服务端 400。本地只做保守预检，
    最终仍以服务端校验为准——这里绝不把非法路径悄悄"修正"成另一个目录。
    """
    value = payload.get("directory", "")
    if not isinstance(value, str):
        raise errors.invalid_input("directory 必须是字符串")
    text = value.strip()
    if text == "":
        return ""
    if text.startswith(("/", "\\")) or _DRIVE_PREFIX.match(text):
        raise errors.invalid_input("directory 必须是库内相对路径（不能是绝对路径）")
    if "\\" in text:
        raise errors.invalid_input("directory 只能使用 / 分隔的库内相对路径")
    segments = text.split("/")
    if any(segment in ("", ".", "..") for segment in segments):
        raise errors.invalid_input("directory 不能包含空段、. 或 .. 路径段")
    return "/".join(segments)
