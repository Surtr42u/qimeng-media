"""平台版本常量：工具包版本、工具契约版本、规则版本与计划版本。

版本语义（ADR-0056 §3）：
- platformVersion：工具包发行版本；新增/修复工具时递增。
- toolContractVersion：工具 ID、输入/输出 Schema 与错误语义的契约版本；
  CLI/MCP 适配器据此判断是否兼容。破坏工具契约时递增。
- rulesVersion / rulepackVersion：领域规则与导游规则包版本；规则变化即递增。
- openapiSha256：api/openapi.yaml 原始字节指纹，只用于来源/构建追踪，
  不再单独决定所有工具失效；每个工具按声明的端点/方法/字段独立核对。
"""
from __future__ import annotations

# 3.0.0（2026-12-06）：Phase 5 MCP 两层漏斗大瘦身——移除 7 个已退役 maintenance.*
# 工具，将 56 工具收口至 ≤19 个高内聚工具；普通写改为一步直执行 + 可选 dryRun；
# 新增 env_paths 零硬编码解析、guide(scene) 导游、batch ingest-local / batch-organize /
# sequence-gaps / allowed-media-types / 离线头像缓存写入等 Phase 5 契约接线。
PLATFORM_VERSION = "3.0.0"

# 4.0.0（2026-12-06）：工具面破坏性重构为 ≤19 个高内聚工具与一步直执行契约。
TOOL_CONTRACT_VERSION = "4.0.0"

# 领域规则包与导游清单版本（与 P5-4b rules.json 同步）。
RULES_VERSION = "2026-12-06.1"
RULEPACK_VERSION = RULES_VERSION

# 规则包（rules.json 与生成物）的 Schema 版本。
RULEPACK_SCHEMA_VERSION = 2

# 计划结构版本（兼容保留，普通写已改为一步直执行 + dryRun）。
PLAN_VERSION = "1.0"

# 过渡兼容：P5-4b 更新 rules.json 前允许规则包保留上一版 platform 声明。
COMPATIBLE_RULE_PLATFORM_VERSIONS = frozenset({"2.0.0", PLATFORM_VERSION})
COMPATIBLE_RULE_CONTRACT_VERSIONS = frozenset({"3.0.0", TOOL_CONTRACT_VERSION})


def version_info() -> dict:
    """返回不依赖文件/网络/环境变量的版本信息。"""
    return {
        "platformVersion": PLATFORM_VERSION,
        "toolContractVersion": TOOL_CONTRACT_VERSION,
        "rulesVersion": RULES_VERSION,
        "rulepackVersion": RULEPACK_VERSION,
        "rulepackSchemaVersion": RULEPACK_SCHEMA_VERSION,
        "planVersion": PLAN_VERSION,
    }
