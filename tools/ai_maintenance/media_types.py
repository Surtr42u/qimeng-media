"""执行端文件分类与未完成临时文件识别；扫描和编号共用扩展名表，不改变服务端 MIME 分类。"""
from pathlib import PurePath

IMAGE_EXTENSIONS = {
    ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".tif", ".tiff", ".avif", ".heic",
}
VIDEO_EXTENSIONS = {
    ".mp4", ".mkv", ".mov", ".webm", ".avi", ".m4v", ".wmv", ".flv", ".mpg", ".mpeg", ".ts",
}
MEDIA_EXTENSIONS = IMAGE_EXTENSIONS | VIDEO_EXTENSIONS

# 常见下载器/浏览器未完成临时后缀（大小写不敏感匹配）
INCOMPLETE_TEMP_EXTENSIONS: tuple[str, ...] = (
    ".part",
    ".tmp",
    ".crdownload",
    ".tdl",
    ".downloading",
    ".aria2",
    ".partial",
)


def is_incomplete_temp_name(name: str) -> bool:
    """判断文件名是否以常见未完成下载临时后缀结尾（大小写不敏感）。"""
    if not isinstance(name, str):
        return False
    lowered = name.strip().lower()
    return bool(lowered) and any(lowered.endswith(ext) for ext in INCOMPLETE_TEMP_EXTENSIONS)


def numbering_category(name: str) -> str:
    extension = PurePath(name).suffix.lower()
    if extension in VIDEO_EXTENSIONS:
        return "video"
    if extension in IMAGE_EXTENSIONS:
        return "image"
    return "other"
