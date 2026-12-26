# 作者体系（两套隔离的来源）

> 本专题是领域规则正文；[领域目录](../DOMAIN_RULES.md)保留原 §编号。公式与常量保持原义，标记「逐字遵守」者未经用户明确要求不得改变。
> **代码落点**：`server/internal/authoring/`（纯函数）、`server/internal/authorattach/`（片段/镜像）、`server/internal/authoredit/`（六用例事务）、`server/internal/authorimport/`（TXT 导入重建）、`server/internal/creatorprofile/`（公开档案/离线头像）、`server/internal/httpapi/authors*.go`。

## 6. 作者体系（两套隔离的来源）

| 维度 | 常规作者 | COS 作者 |
|---|---|---|
| 创建方式 | TXT 导入 / 显式新建 | COS 目录扫描自动创建 |
| 标识 | `generateAuthorId`（留中日文 Unicode、去特殊符号、空格→`_`、小写、空则哈希） | 同规则 + `cos_` 前缀（自然隔离不冲突） |
| 关联方式 | 文件名匹配（精确 + `(1)`/`(2)` 序号容错；**作品名带媒体扩展名时必须同扩展名**，集合=§9 索引白名单 ∪ `wmv/bmp/svg/tiff/tif`） | 扫描记录 `author → files` 映射 |

- **多对多与关注**：删除作者保留文件、删除文件清关联；`PUT /authors/{id}/follow` 为布尔关注标记（取消即清除）。
- **TXT 导入与重建（`authorimport`）**：自动识别旧版格式 A/B/C，语义为「全部已导入 TXT 统一并集重建」（禁止单 TXT 覆盖）；新文件入库自动触发重匹配。
- **COS 目录与展示口径**：
  - 目录支持 `作者/文件`、`作者/作品/文件`、`作者/作品/子目录/文件`；第二段目录落库 `assets.cos_work`（`NULL`=无作品子目录）；卡片标题优先 `cosWork`，`NULL` 回退 `fileName`；
  - 命名约定：`{出处}  {角色}`（两半角空格），《死或生》统一写 `生或死`，双出处 `{出处A}+{出处B}  {角色A}&{角色B}`；
  - **浏览隔离**：常规推荐流与 `/assets` 默认排除 COS；**收藏、历史、搜索与相册默认「全部 = 常规 ∪ COS」**（按需传 `includeCos=false` / `cosOnly=true`）；首页 COS tab = `GET /recommendations?cosOnly=true`（同一套动态自适应推荐算法 v2 独立跑 COS 候选子集，与常规流 100% 物理隔离，见 [推荐专题](recommendation.md)）；
  - **孤立清理与移动重算**：目录空后自动清理零关联孤立 COS 作者；目录改名或文件移出时按新目录首段重算 `cos_work` 与作者映射。

---

### 公开作者档案与离线头像（`creatorprofile`）

- 普通与 COS 作者均按内部 ID 独立存公开档案（昵称、简介、`xProfile` 原文/中文译文 `biographyZh`、头像来源、主页、证据、候选、可选 `remark` ≤500 字），不按显示名合并、不覆盖 TXT 身份；公开自动检查只产待审候选，人工字段须显式保存。
- AI 只读检索走 `GET /api/v1/authors/query`（有界搜索 + keyset 分页），不把缺省计数伪零（见 [作者 API](../api/authors.md)）。
- **迁移与墓碑**：常规改名同事务迁档案且 `revision` 递增；删除与 COS 孤儿清理由触发器 `0021`/`0022` 清档案并推进独立版本墓碑，防同 ID 重建被迟到 PUT 覆盖。
- **离线头像**：与 `avatarUrl` 绑定持久保存（普通资料响应不含图正文），认证头像接口优先读本地图，改换/清空 `avatarUrl` 即清旧图；兼容口径见 [迁移专题](migration.md#作者公开档案)。
- **`xProfile` 译文兼容**：旧客户端保存省略 `xProfile` 保留现值；省略 `biographyZh` 仅在账号与原文一致时保留旧译文，原文变更即失效，显式空串表示人工清空。

---

### 作者挂靠编辑与通用来源词表（ADR-0024）

- **片段本体是唯一真相**：所有常规作者关联与来源变更直接原地写进已导入 TXT 片段（既有作者并入其首个块所在片段 → 否则最近导入片段 → 无片段时建 `authoring.AutoFragmentFilename`），`imported_txt_upload_entries` 仅作重导入保护依据。
- **`PUT /assets/{assetId}/authors`**（`{authorIds, newAuthorNames?}`，需库 `capabilities.authorAttach=true`）：
  - `newAuthorNames` 别名分隔 = **两及以上空白或「 / 」**（无空白 `a/b` 不拆），首规范别名命中已有常规作者即复用（仅大小写相同视同人、空格不同算两人），未命中才新建；非法名（控制字符/空/纯数字/带扩展名/超 200 rune/编号标记形态/归一空）或超 20 项返 400；
  - 新增关联将**最终落盘文件名**幂等追加进作者块（同时对全集逐位自愈补齐缺失作品行，并登记新追加行至 `imported_txt_upload_entries`）；移除遍历全片段删行（精确优先，归一回退保留扩展名防 png/mp4 误伤）。
- **回写身份自洽不变量（逐字遵守）**：任何程序化写块写出前，必须保证块编号行别名经回读所得 `GenerateAuthorID(首别名) == 目标作者 id`（唯一实现 `authoring.AliasesForAuthorID`：依序试别名拆分与单别名含斜杠整串；均不符则返 400 拒写，严禁写身份漂移块）。
- **`GET/PUT /authors/{authorId}/sources`**（仅常规作者，COS 返 400）：`mode=replace` 整体替换、`mode=append`（上传自动挂靠用）词级去重只增不减；**来源=获取渠道/平台名，永不参与 §4 作品出处匹配**。
- **新块与来源区排版规范**：新建块统一与前块**空三行**（`authoring.blockSeparator`）；来源区恒为**单行「来源」标记 + 两空格并排全部词**（`authoring.replaceSourceRegion` 唯一实现，禁一词一行标记，空词集整段移除，解析端按两及以上空白拆多词并兼容旧多行）。
- **`GET/PUT /authors/source-vocabulary`**：持久化通用来源词表（单项 ≤500 rune 禁控制字符、原数组 ≤32 项）；kv 键不存在时自动预填一次（取 ≥2 位不同作者共用的非链接来源词前 20，用户显式清空写空数组不再复活）。
- **上传挂靠与重导入保护**：上传端点保持纯上传，App/Web/AI 入库后独立挂靠（失败不重试上传；AI 未识别作者归既有常规作者 `其他搁置`）。同文件名重导入缺登记条目返 409（`conflictResolution=keep|remove`），编辑主动删掉的登记条目同步修剪防误报 409。
- **服务端硬维护 TXT 作品行与单向镜像**：资产改名/移动（及扫描移动合并）同事务把关联常规作者块内旧文件名行**替换**为新名，扫描删除/回收站物理删除同事务清行（移入回收站不动 TXT），AI/API 层禁自行拼接 TXT；`GET/PUT /authors/mirror` 原子单向写本地主表（合并已核实主页/X/证据链接，失败仅 Warn 不回滚业务）。

---

### 作者管理与原子合并（仅常规作者，COS 返 400）

- **`POST /authors`**：按规范首别名复用既有行或新建零关联常规作者行（不写 TXT 片段；与 COS 撞名 409）。
- **`PUT /authors/{authorId}`（改名）**：原地重写全片段块编号行别名（作品/来源/编号数字不动）→ 首别名身份变化时迁 `followed`/`created_at`/`origin`/`asset_authors`/上传条目/档案并删旧行；撞其他作者（常规/COS）返 **409 不合并**。
- **`DELETE /authors/{authorId}`**：移除全片段整块、删 `asset_authors` 与上传条目、删作者行（**保留媒体文件与资产本体**，不触发重建）。
- **`POST /authors/merge`（原子合并，不可撤销）**：同事务移除 `source` 全片段块并将别名/作品行/来源词保序去重并入 `target` 首块（`target` 无块则在首 `source` 块片段新建；推不出身份返 400）；`asset_authors` 迁移保原 `origin`/`created_at`（双端均有关联保 `target`）；关注布尔并集；**档案不合并字段**（`target` 非空保 `target` 并标 `sourceProfileDiscarded=true`，`target` 空则迁 `source` 档案）；上传条目改指 `target`；最后删 `source` 并由 `0021`/`0022` 推进墓碑，提交后刷新镜像。

---

## 列表计数与加入顺序口径

- **列表计数（ADR-0042）**：作者 `view_count` 仅计关联资产的 `open` 事件，共享作品计入每位关联作者、保留零作品作者；SQL 先按有作者关联的资产预聚合再汇总作者（无逐关联相关子查询）。
- **加入顺序与入库时间**：`txtOrder` 按已存片段及块首次出现顺序生成（忽略排版编号与重复块；COS/未入片段为空，客户端排在清单作者之后按创建时间与 ID 稳定排，倒序分组反转且未知置后）；`addedAtMillis` 为首次入库时刻，重导入与改名不重置。
