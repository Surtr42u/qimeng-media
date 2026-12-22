# subtitle_kit — 本地外挂字幕与静默 ASR 脚手架

本目录提供标准化的本地字幕辅助脚本（不进入 MCP 19 工具面、不访问数据库、不下载远程模型），用于替代每次临场手写一次性 `ffmpeg` / `faster-whisper` / ASS 生成命令。

## 遵循的规范
- **D-19 固定目录拓扑**：`<库根父目录>/5  字幕/<库名>/<相对目录>/<视频主干>.<lang>.ass`（`5  字幕` 含两个空格）。
- **命名与格式**：主干与视频文件名逐字节一致，UTF-8 编码、≤ 8 MiB，ASS `Title` 与视频主干一致，`PlayResX/Y` 与字号随视频分辨率缩放。
- **静默与离线安全**：`ffmpeg` 仅抽取临时 16k 单声道 WAV（不出声），`faster-whisper` 强制 `local_files_only=True` 只使用本地已缓存模型（`Systran/faster-whisper-large-v3` 主力、`Systran/faster-whisper-small` 快速初检），默认拒绝覆盖已有字幕文件。

## 常用命令

```powershell
# 1. 环境自检 + 分辨率探测 + 计算 D-19 落盘路径
python -X utf8 tools/subtitle_kit/subtitle_tool.py probe --video <VIDEO_PATH> --library-root <LIBRARY_ROOT>

# 2. 静默 ASR 转写输出时间轴 JSON（使用本地缓存模型）
python -X utf8 tools/subtitle_kit/subtitle_tool.py transcribe --video <VIDEO_PATH> --out <SEGMENTS_JSON> --model large-v3

# 3. 翻译校对 JSON 后渲染合规 .zh.ass / .en.ass
python -X utf8 tools/subtitle_kit/subtitle_tool.py render --segments <TRANSLATED_JSON> --out <TARGET_ASS> --text-field zh

# 4. 校验生成的字幕是否符合 D-19 规范
python -X utf8 tools/subtitle_kit/subtitle_tool.py validate --video <VIDEO_PATH> --subtitle <TARGET_ASS>
```
