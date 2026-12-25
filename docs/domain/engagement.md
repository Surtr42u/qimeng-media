# 标签/收藏/点赞/时间轴

> 本专题是领域规则正文；[领域目录](../DOMAIN_RULES.md)保留原 §编号。双域层级标签规则由 [ADR-0060](../adr/0060-双域内置层级标签与动态自适应推荐.md) 确立（Migration `0031`）。
> **代码落点**：`server/internal/httpapi/{tags,engagement,playback,history}.go`、`server/internal/mediawrite/{tags,tags_tree,sidecar_import,sidecar_import_plan}.go`、`server/internal/eventstats/`、`server/internal/store/queries/{tags,view_events}.sql`。

## 7. 双域内置层级标签/收藏/点赞/时间轴

- **双域独立作用域（`scope`）**：内置平行两池——`video`（仅 `video` 资产）与 `image`（统一覆盖 `image` 与 `animated_image` 动图资产）。唯一约束为 `UNIQUE(scope, name)`，两池同名主题（如 `丝袜`/`黑丝`）互不冲突；既有历史标签无损归入 `video` 池。标签**不写入媒体文件**，保持明文/FTS 可检索且不做加密（沿用 ADR-0052）。
- **3 级层级树与服务端硬校验**：`parent_id` 指向同 `scope` 上级节点（`ON DELETE SET NULL`），硬上限 **3 级**（根=1、子=2、孙=3）；服务端强制拒绝自引用、成环、跨 `scope` 设父及跨 `scope` 绑标（统一返回 `400 INVALID_PARAM`）。
- **写时补祖先 / 删父联删子孙**：给资产挂子或孙标签时，事务内自动补齐其所有祖先标签；解除某父标签时（无论 `PUT /assets/{id}/tags` 整体替换还是 `DELETE /assets/{id}/tags/{tag}` 单解绑），事务内联动解除该资产上该父标签的全部子孙标签，并刷新 `tag_set_updated_at`。
- **隐标签（`hidden`）**：`PATCH /api/v1/tags/{tagId}` 可改名、调父（含显式 `clearParent: true` 升级顶级）与切换 `hidden`。隐标签默认不在筛选面板与详情常用选择器展示（UI 提供「显示隐藏」开关管理），但**层级关系、`assets_fts` 全文搜索与推荐算法照常生效**。
- **删除父标签 3 策略**：`DELETE /api/v1/tags/{tagId}` 删除含子标签的父标签且未传 `childPolicy` 时，返回 `409 TAG_HAS_CHILDREN`（附 `childCount`/`directChildCount`/`affectedAssetCount`）；前端引导 3 选 1：① 设为隐标签继续使用（`PATCH hidden=true`）；② `childPolicy=promote` 仅删父并把子标签升级至原祖父/顶级；③ `childPolicy=cascade` 连同全部子孙标签删除并刷新受影响资产 `tag_set_updated_at`。
- **标签排序与逐条解除**：`GET /api/v1/tags`（支持 `scope`/`includeHidden`）按 UTF-8 `name` 升序返回，双端多选池在展示层统一按中文拼音 + 数字自然序重排（见 [GUIDE_UI](../GUIDE_UI.md#共同约束)）；详情页已挂标签维持关联时间倒序（`PUT` 替换即刷新全部关联时间，`DELETE /assets/{id}/tags/{tag}` 按资产所属 `scope` 幂等解绑且不动未涉及标签的 `created_at`）。
- **受控 sidecar 导入 CLI**：私有标注产物严禁入仓或硬编码进迁移；独立管理员子命令 `qimeng-server import-tag-sidecar` 默认 `--dry-run`，正式 `--apply` 前强验 `integrity_check` 并自动生成 `0600` 在线热备快照，单事务幂等写入（含 `后入→后入式`、`束缚→拘束` 命名归一与祖先补齐）。
- **收藏 / 关注 / 点赞**：收藏与关注为无次数布尔标记（关注对象为作者，见 §6）；点赞每资产每日可赞一次、次日重置（§5）。
- **时间轴标签**：视频内时间点标记（`assetId` + 毫秒 + 名称 + 可选 hex 6 位 `color`），与文件标签完全独立；缺省颜色服务端不存储、客户端自兜底。
