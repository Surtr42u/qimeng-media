# 历史跨端迁移规则与保留数据口径（`qimeng_backup.json` 已退役）

> 本专题是领域规则正文；[领域目录](../DOMAIN_RULES.md)保留原 §编号。
> **代码落点**：`server/internal/store/provenance.go`、`server/internal/authorattach/`、`server/internal/backup/`、`server/cmd/qimeng/`（`restore-snapshot`）。

> **Phase 1 退役说明（2026-11-30，`P1-2`）**：跨端便携 JSON 备份端点（`/api/v1/import|export/qimeng-backup`）及 `portablebackup`/`localsync`/`syncchannel` 包已随单中心收口整体退役（更早 v1 映射见 [LEGACY_BACKUP_V1](../history/LEGACY_BACKUP_V1.md)）。当前灾备与跨机迁移统一走 **SQLite 在线热备快照（`VACUUM INTO` + `.sha256`）+ `qimeng-server restore-snapshot` 离线恢复 CLI**（见 [RESTORE](../RESTORE.md) 与 [备份 API](../api/backup.md)）。

## 10. 仍在生效的保留数据口径

以下规则原随 v2 迁移引入，现作为**存量表语义、溯源词表、离线头像与作者总表规则**持续有效：

- **历史迁移与个人数据守恒**：`server/migrations/0001`–`0028`、已迁入浏览事件（`view_events`/`portable_event_identity`）及历史表数据完整保留，严禁清空或改写历史迁移。
- **标签组更新时间**：`assets.tag_set_updated_at`（RFC3339，`''`=未知）在任何标签组变更（替换 PUT、单解绑、删标签级联）时随动刷新为服务器当前时刻。
- **关联溯源词表（ADR-0032，唯一源 `server/internal/store/provenance.go`）**：
  - `origin` 受控词表：`client`（Web/App 端点）、`txt`（TXT 导入重建）、`import`（历史备份导入）、`local-sync`（历史本机同步）、`scanner`（角色/COS 扫描派生）、`legacy`（0016 存量回填=不可考）；
  - `created_at` 统一 RFC3339 毫秒文本，`NULL` 或 0004 epoch 哨兵表示不可考；详情视图 `AssetDetailTag`/`AssetDetailAuthor` 纯只读透传 `origin` + `createdAtMillis`（角色行不入详情溯源面）。
- **作者 TXT 作品行一致性与两代镜像布局**：
  - 资产改名/移动同事务替换常规作者块旧文件名行、物理删除清行（移入回收站不动 TXT）；
  - 服务端作者总表镜像支持按路径祖先（`当前`/`current`）推导同根兄弟 `上次`/`previous` 两代目录轮换及 `.sha256`（兼容旧 flat3 三代读取，详见 [authors API](../api/authors.md#作者总表镜像的两代分代目录2026-11-07)）；合成主表来源区合并已核实主页/X/证据链接，候选不写入。

### 作者公开档案

- 离线头像图片随附属公开档案持久化保存（标准 Base64 解码 ≤ 2 MiB，仅 PNG/JPEG/GIF/WebP，绑定有效非空公网 HTTPS `avatarUrl`），普通 `GET /profile` 排除图片正文，认证头像端点 `GET /profile/avatar` 优先返回本地缓存，改换或清空 `avatarUrl` 即清除旧图。
- 离线头像现行写入通道已于 Phase 5 收口为 `PUT /api/v1/authors/{authorId}/profile/avatar`（见 [SECURITY「作者公开资料出站访问」](../SECURITY.md#作者公开资料出站访问) 与 [AI_PLATFORM_TASKBOOK §21](../AI_PLATFORM_TASKBOOK.md#21-新作者头像离线缓存写入缺口2026-12-06)）；历史通过 v2 备份导入的作者档案、离线头像与 `xProfile` 数据继续沿用同一档案存储结构与 `0021`/`0022` 版本墓碑语义。
