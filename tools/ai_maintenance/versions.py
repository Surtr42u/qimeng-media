"""平台版本常量：工具包版本、工具契约版本与计划版本。

版本语义（ADR-0056 §3）：
- platformVersion：工具包发行版本；新增/修复工具时递增。
- toolContractVersion：工具 ID、输入/输出 Schema 与错误语义的契约版本；
  CLI/MCP 适配器据此判断是否兼容。破坏工具契约时递增。
- rulepackVersion：rules.json 领域规则的版本；规则变化即递增。
- openapiSha256：api/openapi.yaml 原始字节指纹，只用于来源/构建追踪，
  不再单独决定所有工具失效；每个工具按声明的端点/方法/字段独立核对。

三个版本各自独立：修改规则不需要改代码，新增无关业务字段不应让工具失效。
"""
from __future__ import annotations

# 工具包发行版本（语义化版本）。
# 2.0.0（2026-11-30）：Phase 1 瘦身破坏性移除已退役跨端/ADB/便携备份工具与目标
# （backup.export、device.apply.*、device.info/push/pull、device.sync 配方、
# android-embedded 目标与 backup/device 域及对应权限）。
# 1.8.1（2026-11-28）：本机直接入库审查修复（超时预算、失败附已完成清单、确定未写入
# 不进未决、move 源未删/幂等内容不一致报错）。
# 1.8.0（2026-11-28）：本机直接入库 asset.ingest.local.prepare / asset.ingest.local
# （同机/同分区移动入库，替代本机大文件的 HTTP 流式上传）。
# 1.7.1（2026-11-15）：审查修复（研究产物不枚举任意目录、planRef 预留前解析、
# 本地研究副作用不进入业务未决写入、artifact 文本 fd 校验/孤儿清理等）。
# 1.7.0（2026-11-14）：纯素材作品研究、artifactRef 受控研究产物、可信端
# 未决写入核销/预算续期入口与可移植分发工具包。
# 1.6.0（2026-11-14）：默认只读、任务授权/会话预算、MCP惰性发现与有界续读。
# 1.5.0（2026-11-12）：上传/扫描接线，命名按图片/视频分序与计划版本校验。
# 1.4.1（2026-11-10）：PR #53 合并前安全修复（原语 partial/failed、覆盖/同文件
# 保护、ADB 拉取、probe 条件副作用、Gate 范围）；工具契约版本保持 1.4.0。
PLATFORM_VERSION = "2.0.0"

# 工具契约版本（工具 ID/Schema/错误语义）。
# 1.1.0（2026-11-08）：新增外部执行器控制面、设备结果包、备份导出、研究工具族
# 与回收站/标签工具，并新增 backup.export / device.apply / maintenance.execute /
# trash.restore / asset.delete / asset.write 权限。
# 1.2.0（2026-11-10）：新增 platform.context 元工具与 media.organize.prepare 的
# scan 模式（只读内容对齐/去重/序号建议）；能力核对拆分 apiStatus 与实现状态。
# 1.3.0（2026-11-10）：新增 author.create、platform.recipe 与可执行 recipe/原语
# （media.probe/media.fingerprint/media.contact_sheet/device.push 等）；新增 recipe
# 与 target 运行形态。旧计划必须用当前工具包重新 prepare。
# 1.4.0（2026-11-10）：新增 files.storages/files.search 本地文件发现（不透明
# fileRef）、research.media.probe 的 fileRefs 输入、local.files.write/local.device
# 权限与 PATH_*/FILE_REF_*/RECIPE_* 错误码；可用性维度拆分为 availability。
# 2.1.0（2026-11-14）：新增 research.work、platform.artifact.read 与
# researchArtifacts 规则；research.lens/research.image.search 接受 artifactRef/
# jobsRef，research.media.probe 输出 frameRefs/artifactRefs。工具 ID 与权限面
# 扩展属于契约变化，旧计划必须用当前工具包重新 prepare。
# 2.2.0（2026-11-28）：新增 asset.ingest.local.prepare / asset.ingest.local 与本机
# 直接入库错误码（NOT_IN_STORAGE_ROOT/SOURCE_IN_LIBRARY_ROOT/TARGET_EXISTS/
# API_UNAVAILABLE/STORAGE_UNAVAILABLE）；复用 asset.upload 权限，不新增权限门。
# 工具 ID 扩展属于契约变化，但已有工具 Schema/语义未变，旧计划仍按原工具校验。
# 3.0.0（2026-11-30）：破坏性移除已退役的 backup.export 与 device.apply.{prepare,
# submit,status} 4 个工具、backup/device 2 个领域及 backup.export/device.apply/
# local.device 3 个权限；旧计划必须用当前工具包重新 prepare。
TOOL_CONTRACT_VERSION = "3.0.0"

# 规则包（rules.json 与生成物）的 Schema 版本。
RULEPACK_SCHEMA_VERSION = 2

# 计划结构版本；apply 侧拒绝其他版本的计划。
PLAN_VERSION = "1.0"


def version_info() -> dict:
    """返回不依赖文件/网络/环境变量的版本信息。"""
    return {
        "platformVersion": PLATFORM_VERSION,
        "toolContractVersion": TOOL_CONTRACT_VERSION,
        "rulepackSchemaVersion": RULEPACK_SCHEMA_VERSION,
        "planVersion": PLAN_VERSION,
    }
