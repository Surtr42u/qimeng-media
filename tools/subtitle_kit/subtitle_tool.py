"""本地外挂字幕与静默 ASR 脚手架（遵循 D-19 拓扑与 rules.json 字幕约定）。

职责边界：
- 纯本地只读/受控辅助工具，不走 Go 服务端、不写数据库、不下载远程模型；
- `probe`：自检本机 ffmpeg/ffprobe/faster-whisper/HF 缓存，探测视频分辨率并计算
  D-19 规范输出路径、PlayRes 与推荐字号；
- `transcribe`：静默抽取 16k 单声道 WAV 并以 local_files_only=True 调用已缓存
  faster-whisper 模型输出时间轴 JSON；
- `render`：把翻译/校对后的 JSON 片段渲染为合规 UTF-8 ASS v4+（Title 与视频主干
  逐字节一致、按分辨率缩放 PlayRes/字号、≤8MiB、默认拒覆已有文件）；
- `validate`：校验已有字幕文件是否满足 D-19 命名、编码、体积、ASS Title 与目录规范。
"""
from __future__ import annotations

import argparse
import importlib.util
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Any

# D-19 服务端固定常量（数字 5 + 两个空格），严禁修改
SUBTITLE_DIR_NAME = "5  字幕"
MAX_SUBTITLE_BYTES = 8 * 1024 * 1024
ALLOWED_EXTENSIONS = (".ass", ".ssa", ".srt", ".vtt")
MODEL_REPOS = {
    "large-v3": "Systran/faster-whisper-large-v3",
    "small": "Systran/faster-whisper-small",
}
_LANG_RE = re.compile(r"^[A-Za-z]{2,8}(?:-[A-Za-z0-9]{2,8})?$")
_SUBPROCESS_FLAGS = subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0


def _hf_cache_dir(env: dict[str, str] | None = None) -> Path:
    source = env if env is not None else os.environ
    for key in ("HF_HUB_CACHE", "HUGGINGFACE_HUB_CACHE"):
        raw = str(source.get(key) or "").strip()
        if raw:
            return Path(raw)
    hf_home = str(source.get("HF_HOME") or "").strip()
    if hf_home:
        return Path(hf_home) / "hub"
    return Path.home() / ".cache" / "huggingface" / "hub"


def detect_cached_models(env: dict[str, str] | None = None) -> dict[str, bool]:
    """只读检测本地 HuggingFace 缓存中是否已有 faster-whisper 模型快照（绝不触发下载）。"""
    hub = _hf_cache_dir(env)
    found: dict[str, bool] = {}
    for alias, repo in MODEL_REPOS.items():
        cache_dir = hub / ("models--" + repo.replace("/", "--")) / "snapshots"
        ok = False
        if cache_dir.is_dir():
            try:
                for snap in cache_dir.iterdir():
                    if snap.is_dir() and (snap / "model.bin").is_file():
                        ok = True
                        break
            except OSError:
                ok = False
        found[alias] = ok
    return found


def find_binary(name: str, env_keys: tuple[str, ...], env: dict[str, str] | None = None) -> str | None:
    source = env if env is not None else os.environ
    for key in env_keys:
        raw = str(source.get(key) or "").strip()
        if raw:
            candidate = Path(raw)
            if candidate.is_file():
                return str(candidate)
            resolved = shutil.which(raw)
            if resolved:
                return resolved
    return shutil.which(name)


def compute_ass_layout(width: int, height: int) -> dict[str, int]:
    """按视频分辨率计算规范 PlayRes、推荐字号与边距（横屏/竖屏自适应）。"""
    w = max(320, int(width or 1920))
    h = max(240, int(height or 1080))
    # PlayRes 直接对齐真实分辨率，避免拉伸变形；字号按短边比例计算
    short_edge = min(w, h)
    if h > w:
        # 竖屏视频：宽度较窄，字号略收紧防止频繁换行
        font_size = max(24, round(short_edge * 0.048))
        margin_v = max(28, round(h * 0.055))
        margin_h = max(24, round(w * 0.05))
    else:
        # 横屏视频（1080p -> ~54px, 720p -> ~36px, 4K -> ~108px）
        font_size = max(26, round(short_edge * 0.050))
        margin_v = max(24, round(h * 0.045))
        margin_h = max(30, round(w * 0.04))
    outline = max(2, round(font_size * 0.055))
    shadow = max(1, round(font_size * 0.025))
    return {
        "playResX": w,
        "playResY": h,
        "fontSize": font_size,
        "outline": outline,
        "shadow": shadow,
        "marginL": margin_h,
        "marginR": margin_h,
        "marginV": margin_v,
    }


def compute_d19_paths(
    video_path: Path,
    library_root: Path,
    *,
    library_name: str | None = None,
    langs: tuple[str, ...] = ("zh", "en"),
) -> dict[str, Any]:
    """按 D-19 固定拓扑计算外挂字幕目标目录与文件路径：<库根父目录>/5  字幕/<库名>/<相对目录>/<主干>.<lang>.ass。"""
    resolved_lib = library_root.resolve(strict=False)
    resolved_video = video_path.resolve(strict=False)
    lib_label = (library_name or resolved_lib.name).strip()
    if not lib_label:
        raise ValueError("无法确定媒体库名称")
    try:
        rel_parent = resolved_video.parent.relative_to(resolved_lib)
    except ValueError:
        rel_parent = Path(".")
    sub_dir = resolved_lib.parent / SUBTITLE_DIR_NAME / lib_label / rel_parent
    stem = video_path.stem
    targets: dict[str, dict[str, Any]] = {}
    for lang in langs:
        out = sub_dir / f"{stem}.{lang}.ass"
        targets[lang] = {
            "path": str(out),
            "exists": out.is_file(),
        }
    existing: list[str] = []
    if sub_dir.is_dir():
        prefix = stem + "."
        try:
            for item in sorted(sub_dir.iterdir()):
                if item.is_file() and item.name.startswith(prefix) and item.suffix.lower() in ALLOWED_EXTENSIONS:
                    existing.append(item.name)
        except OSError:
            pass
    return {
        "subtitleDir": str(sub_dir),
        "videoStem": stem,
        "targets": targets,
        "existingMatchingFiles": existing,
    }


def probe_video_media(video_path: Path, ffprobe_bin: str | None) -> dict[str, Any]:
    if not ffprobe_bin:
        return {"available": False, "error": "ffprobe_not_found"}
    cmd = [
        ffprobe_bin,
        "-v", "error",
        "-show_entries", "format=duration:stream=codec_type,codec_name,width,height",
        "-of", "json",
        str(video_path),
    ]
    proc = subprocess.run(
        cmd,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=30,
        shell=False,
        creationflags=_SUBPROCESS_FLAGS,
    )
    if proc.returncode != 0:
        return {"available": False, "error": (proc.stderr or "ffprobe_failed").strip()[:200]}
    data = json.loads(proc.stdout or "{}")
    streams = data.get("streams") or []
    video_stream = next((s for s in streams if s.get("codec_type") == "video"), None)
    audio_streams = [s for s in streams if s.get("codec_type") == "audio"]
    duration_raw = (data.get("format") or {}).get("duration")
    try:
        duration_sec = round(float(duration_raw), 3) if duration_raw is not None else None
    except ValueError:
        duration_sec = None
    width = int(video_stream.get("width") or 0) if video_stream else 0
    height = int(video_stream.get("height") or 0) if video_stream else 0
    return {
        "available": True,
        "width": width,
        "height": height,
        "durationSec": duration_sec,
        "videoCodec": video_stream.get("codec_name") if video_stream else None,
        "hasAudio": bool(audio_streams),
        "audioCodecs": [s.get("codec_name") for s in audio_streams if s.get("codec_name")],
    }


def format_ass_timestamp(seconds: float) -> str:
    """将秒数格式化为 ASS 时间戳 H:MM:SS.cc（百分之一秒）。"""
    total_cs = max(0, int(round(float(seconds) * 100)))
    cs = total_cs % 100
    total_s = total_cs // 100
    s = total_s % 60
    total_m = total_s // 60
    m = total_m % 60
    h = total_m // 60
    return f"{h}:{m:02d}:{s:02d}.{cs:02d}"


def _escape_ass_text(text: str) -> str:
    cleaned = str(text or "").replace("\r\n", "\n").replace("\r", "\n").strip()
    return cleaned.replace("\n", r"\N")


def render_ass_text(
    segments: list[dict[str, Any]],
    *,
    title: str,
    width: int = 1920,
    height: int = 1080,
    font_name: str = "Microsoft YaHei",
    text_field: str = "text",
    original_script: str = "",
    timing_source: str = "",
) -> str:
    """生成规范 UTF-8 ASS v4+ 文本，Title 与视频主干逐字节一致。"""
    layout = compute_ass_layout(width, height)
    header = [
        "[Script Info]",
        f"Title: {title}",
        "ScriptType: v4.00+",
        "WrapStyle: 0",
        "ScaledBorderAndShadow: yes",
        f"PlayResX: {layout['playResX']}",
        f"PlayResY: {layout['playResY']}",
    ]
    if original_script:
        header.append(f"Original Script: {original_script}")
    if timing_source:
        header.append(f"; Timing Source: {timing_source}")

    styles = [
        "",
        "[V4+ Styles]",
        "Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, "
        "Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, "
        "Shadow, Alignment, MarginL, MarginR, MarginV, Encoding",
        (
            f"Style: Default,{font_name},{layout['fontSize']},&H00FFFFFF,&H000000FF,&H00000000,&H64000000,"
            f"0,0,0,0,100,100,0,0,1,{layout['outline']},{layout['shadow']},2,"
            f"{layout['marginL']},{layout['marginR']},{layout['marginV']},1"
        ),
    ]
    events = [
        "",
        "[Events]",
        "Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text",
    ]
    for seg in segments:
        if not isinstance(seg, dict):
            continue
        raw_text = seg.get(text_field)
        if raw_text is None and text_field != "text":
            raw_text = seg.get("text")
        text = _escape_ass_text(raw_text or "")
        if not text:
            continue
        start = format_ass_timestamp(seg["start"])
        end = format_ass_timestamp(seg["end"])
        style = str(seg.get("style") or "Default").replace(",", " ")
        events.append(f"Dialogue: 0,{start},{end},{style},,0,0,0,,{text}")

    return "\n".join(header + styles + events) + "\n"


def validate_subtitle(video_path: Path, subtitle_path: Path) -> dict[str, Any]:
    """校验单个外挂字幕文件是否满足 D-19 命名、编码、大小与 ASS Title 规范。"""
    issues: list[str] = []
    warnings: list[str] = []
    if not subtitle_path.is_file():
        return {"ok": False, "issues": ["字幕文件不存在"], "warnings": []}

    size = subtitle_path.stat().st_size
    if size == 0:
        issues.append("字幕文件为空（0 字节）")
    elif size > MAX_SUBTITLE_BYTES:
        issues.append(f"字幕文件超过 8 MiB 上限（{size} bytes）")

    ext = subtitle_path.suffix.lower()
    if ext not in ALLOWED_EXTENSIONS:
        issues.append(f"不支持的字幕扩展名：{ext}")

    expected_stem = video_path.stem
    name_no_ext = subtitle_path.stem
    lang = ""
    if "." in name_no_ext:
        sub_stem, candidate_lang = name_no_ext.rsplit(".", 1)
        if _LANG_RE.match(candidate_lang):
            lang = candidate_lang
        else:
            sub_stem = name_no_ext
            warnings.append(f"未识别语言后缀：{candidate_lang}")
    else:
        sub_stem = name_no_ext
        warnings.append("字幕文件名未带语言后缀（推荐 .zh.ass / .en.ass）")

    if sub_stem != expected_stem:
        issues.append("字幕文件名主干与视频文件名主干未逐字节一致")

    if SUBTITLE_DIR_NAME not in subtitle_path.parts:
        warnings.append(f"字幕路径不在 D-19 标准目录 '{SUBTITLE_DIR_NAME}' 下")

    content = ""
    try:
        content = subtitle_path.read_text(encoding="utf-8")
    except UnicodeDecodeError:
        issues.append("字幕文件不是有效 UTF-8 编码")

    ass_title = None
    if content and ext in (".ass", ".ssa"):
        for line in content.splitlines():
            if line.startswith("Title:"):
                ass_title = line.split(":", 1)[1].strip()
                break
        if ass_title != expected_stem:
            issues.append("ASS Title 字段与视频主干不一致")
        if "[Events]" not in content or "Dialogue:" not in content:
            warnings.append("ASS 文件中未检测到 Dialogue 字幕行")

    return {
        "ok": len(issues) == 0,
        "sizeBytes": size,
        "extension": ext,
        "lang": lang or None,
        "assTitle": ass_title,
        "issues": issues,
        "warnings": warnings,
    }


def _cmd_probe(args: argparse.Namespace) -> dict[str, Any]:
    video = Path(args.video)
    if not video.is_file():
        raise FileNotFoundError(f"视频文件不存在：{video.name}")
    ffmpeg_bin = find_binary("ffmpeg", ("QIMENG_AI_FFMPEG", "QIMENG_FFMPEG"))
    ffprobe_bin = find_binary("ffprobe", ("QIMENG_AI_FFPROBE", "QIMENG_FFPROBE"))
    fw_installed = importlib.util.find_spec("faster_whisper") is not None
    cached_models = detect_cached_models()
    media = probe_video_media(video, ffprobe_bin)
    layout = compute_ass_layout(media.get("width") or 1920, media.get("height") or 1080)
    out: dict[str, Any] = {
        "videoName": video.name,
        "videoStem": video.stem,
        "environment": {
            "ffmpegAvailable": bool(ffmpeg_bin),
            "ffprobeAvailable": bool(ffprobe_bin),
            "fasterWhisperInstalled": fw_installed,
            "cachedModels": cached_models,
            "recommendedModel": "large-v3" if cached_models.get("large-v3") else ("small" if cached_models.get("small") else None),
        },
        "media": media,
        "recommendedAssLayout": layout,
    }
    if args.library_root:
        out["d19"] = compute_d19_paths(
            video,
            Path(args.library_root),
            library_name=args.library_name,
        )
    return out


def _cmd_transcribe(args: argparse.Namespace) -> dict[str, Any]:
    video = Path(args.video)
    if not video.is_file():
        raise FileNotFoundError(f"视频文件不存在：{video.name}")
    ffmpeg_bin = find_binary("ffmpeg", ("QIMENG_AI_FFMPEG", "QIMENG_FFMPEG"))
    ffprobe_bin = find_binary("ffprobe", ("QIMENG_AI_FFPROBE", "QIMENG_FFPROBE"))
    if not ffmpeg_bin:
        raise RuntimeError("未找到 ffmpeg，无法抽取音频")
    if importlib.util.find_spec("faster_whisper") is None:
        raise RuntimeError("当前 Python 未安装 faster-whisper")

    model_alias = args.model
    repo_id = MODEL_REPOS.get(model_alias, model_alias)
    cached = detect_cached_models()
    if model_alias in cached and not cached[model_alias]:
        raise RuntimeError(f"本地 HuggingFace 缓存未找到已下载模型：{repo_id}（为避免静默大下载，已拒绝联网拉取）")

    media = probe_video_media(video, ffprobe_bin)
    if media.get("available") and not media.get("hasAudio"):
        raise RuntimeError("视频无音轨，无需 ASR 转写")

    with tempfile.TemporaryDirectory(prefix="qimeng-asr-") as tmp_dir:
        wav_path = Path(tmp_dir) / "audio_16k.wav"
        cmd = [
            ffmpeg_bin,
            "-nostdin",
            "-loglevel", "error",
            "-y",
            "-i", str(video),
            "-vn",
            "-ac", "1",
            "-ar", "16000",
            "-f", "wav",
            str(wav_path),
        ]
        proc = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=300,
            shell=False,
            creationflags=_SUBPROCESS_FLAGS,
        )
        if proc.returncode != 0 or not wav_path.is_file():
            raise RuntimeError(f"ffmpeg 抽音失败：{(proc.stderr or '').strip()[:240]}")

        from faster_whisper import WhisperModel  # type: ignore

        compute_type = args.compute_type
        if compute_type == "auto":
            compute_type = "float16" if args.device == "cuda" else "int8"
        model = WhisperModel(
            repo_id,
            device=args.device,
            compute_type=compute_type,
            local_files_only=True,
        )
        lang_arg = None if args.language == "auto" else args.language
        raw_segments, info = model.transcribe(
            str(wav_path),
            language=lang_arg,
            vad_filter=not args.no_vad,
            beam_size=args.beam_size,
        )
        segments = []
        for idx, seg in enumerate(raw_segments, start=1):
            text = str(seg.text or "").strip()
            if not text:
                continue
            segments.append({
                "index": idx,
                "start": round(float(seg.start), 3),
                "end": round(float(seg.end), 3),
                "text": text,
            })

    payload = {
        "videoName": video.name,
        "videoStem": video.stem,
        "width": media.get("width") or 1920,
        "height": media.get("height") or 1080,
        "durationSec": media.get("durationSec"),
        "model": repo_id,
        "detectedLanguage": getattr(info, "language", None),
        "languageProbability": round(float(getattr(info, "language_probability", 0.0) or 0.0), 4),
        "segmentCount": len(segments),
        "segments": segments,
    }
    if args.out:
        out_path = Path(args.out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")
        return {
            "ok": True,
            "out": str(out_path),
            "segmentCount": len(segments),
            "detectedLanguage": payload["detectedLanguage"],
            "model": repo_id,
        }
    return payload


def _cmd_render(args: argparse.Namespace) -> dict[str, Any]:
    src = Path(args.segments)
    data = json.loads(src.read_text(encoding="utf-8"))
    if isinstance(data, list):
        segments = data
        meta: dict[str, Any] = {}
    elif isinstance(data, dict) and isinstance(data.get("segments"), list):
        segments = data["segments"]
        meta = data
    else:
        raise ValueError("segments JSON 必须是数组或含 segments 数组的对象")

    title = args.title or str(meta.get("videoStem") or "").strip()
    if not title:
        raise ValueError("必须提供 --title 或在 segments JSON 中包含 videoStem")
    width = args.width or int(meta.get("width") or 1920)
    height = args.height or int(meta.get("height") or 1080)
    ass_text = render_ass_text(
        segments,
        title=title,
        width=width,
        height=height,
        font_name=args.font,
        text_field=args.text_field,
        original_script=args.original_script or "",
        timing_source=args.timing_source or "",
    )
    encoded = ass_text.encode("utf-8")
    if len(encoded) > MAX_SUBTITLE_BYTES:
        raise ValueError(f"渲染结果超过 8 MiB 上限（{len(encoded)} bytes）")

    out_path = Path(args.out)
    if out_path.exists() and not args.overwrite:
        raise FileExistsError(f"目标字幕已存在，拒绝覆盖（如需覆盖请显式传 --overwrite）：{out_path.name}")
    out_path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=".sub-", suffix=".tmp", dir=str(out_path.parent))
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(encoded)
        os.replace(tmp_name, out_path)
    except Exception:
        try:
            os.unlink(tmp_name)
        except OSError:
            pass
        raise
    return {
        "ok": True,
        "out": str(out_path),
        "sizeBytes": len(encoded),
        "title": title,
        "playResX": max(320, width),
        "playResY": max(240, height),
        "dialogueLines": ass_text.count("\nDialogue: "),
    }


def _cmd_validate(args: argparse.Namespace) -> dict[str, Any]:
    return validate_subtitle(Path(args.video), Path(args.subtitle))


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="绮梦影库本地 D-19 字幕与静默 ASR 脚手架")
    sub = parser.add_subparsers(dest="command", required=True)

    p_probe = sub.add_parser("probe", help="自检 ASR 环境、探测视频分辨率并计算 D-19 输出路径")
    p_probe.add_argument("--video", required=True, help="视频文件路径")
    p_probe.add_argument("--library-root", default="", help="可选：媒体库根路径，用于计算 D-19 字幕落盘路径")
    p_probe.add_argument("--library-name", default="", help="可选：媒体库名称（默认取 library-root 目录名）")

    p_tr = sub.add_parser("transcribe", help="静默抽音并调用本地缓存 faster-whisper 输出时间轴 JSON")
    p_tr.add_argument("--video", required=True, help="视频文件路径")
    p_tr.add_argument("--out", default="", help="输出 JSON 路径（不传则打印到 stdout）")
    p_tr.add_argument("--model", default="large-v3", help="模型别名（large-v3 / small）或仓库 ID")
    p_tr.add_argument("--language", default="auto", help="语种代码（如 en/ja/zh 或 auto）")
    p_tr.add_argument("--device", default="auto", choices=("auto", "cpu", "cuda"), help="推理设备")
    p_tr.add_argument("--compute-type", default="auto", help="量化精度（auto/int8/float16/float32）")
    p_tr.add_argument("--beam-size", type=int, default=5, help="beam size")
    p_tr.add_argument("--no-vad", action="store_true", help="禁用 VAD 过滤")

    p_ren = sub.add_parser("render", help="按 D-19 规范把翻译后的片段 JSON 渲染为 UTF-8 ASS")
    p_ren.add_argument("--segments", required=True, help="片段 JSON 文件路径")
    p_ren.add_argument("--out", required=True, help="目标 .ass 路径")
    p_ren.add_argument("--title", default="", help="ASS Title（必须与视频主干逐字节一致）")
    p_ren.add_argument("--width", type=int, default=0, help="视频宽（默认取 JSON 中 width 或 1920）")
    p_ren.add_argument("--height", type=int, default=0, help="视频高（默认取 JSON 中 height 或 1080）")
    p_ren.add_argument("--font", default="Microsoft YaHei", help="字体名")
    p_ren.add_argument("--text-field", default="text", help="读取的文本字段名（如 text / zh / en）")
    p_ren.add_argument("--original-script", default="", help="可选 Original Script 标注（如硬字幕来源）")
    p_ren.add_argument("--timing-source", default="", help="可选 Timing Source 注释")
    p_ren.add_argument("--overwrite", action="store_true", help="显式允许覆盖已有字幕文件")

    p_val = sub.add_parser("validate", help="校验外挂字幕是否满足 D-19 命名/编码/体积/Title 规范")
    p_val.add_argument("--video", required=True, help="视频文件路径")
    p_val.add_argument("--subtitle", required=True, help="字幕文件路径")
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    handlers = {
        "probe": _cmd_probe,
        "transcribe": _cmd_transcribe,
        "render": _cmd_render,
        "validate": _cmd_validate,
    }
    try:
        result = handlers[args.command](args)
    except Exception as exc:  # noqa: BLE001
        print(json.dumps({"ok": False, "error": type(exc).__name__, "message": str(exc)}, ensure_ascii=False), file=sys.stderr)
        return 1
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0 if result.get("ok", True) else 1


if __name__ == "__main__":
    sys.exit(main())
