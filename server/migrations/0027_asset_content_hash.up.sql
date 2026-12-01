-- 0027_asset_content_hash: 内容 SHA-256 指纹、原件乐观锁版本、文件意图恢复账本与同指纹合并审计表（Phase 4 D-08/D-09/D-10/D-11）。
--
-- 1. assets 扩展两列：
--    - content_sha256: 可空 64 位小写 hex；直传/分片上传边写边算，ingest-local 同盘未撞大小
--      保持 NULL 交后台单并发限速 Worker 补算，日常扫描 size/mtime 变化时置 NULL 待重算。
--    - content_version: 初始 1，原件无损替换（P4-3）时乐观锁校验并递增。
--    - idx_assets_content_sha256: 服务按哈希查重与体检分组；
--    - idx_assets_size_bytes: 服务 ingest-local 同盘移动按大小预检快路径（D-09）。
-- 2. file_intents（D-10）：仅记录进行中（in-flight）的物理文件操作，成功提交时同事务删除，
--    常态为空表，仅进程崩溃重启时供恢复编排消费；与已完成态 upload_receipts 与回收站 TrashMeta 零双状态源。
-- 3. asset_merges（D-11）：同指纹重复合并的不可篡改审计与幂等回执表。

ALTER TABLE assets ADD COLUMN content_sha256 TEXT;
ALTER TABLE assets ADD COLUMN content_version INTEGER NOT NULL DEFAULT 1;

CREATE INDEX idx_assets_content_sha256 ON assets(content_sha256);
CREATE INDEX idx_assets_size_bytes ON assets(size_bytes);

CREATE TABLE file_intents (
    intent_id    TEXT PRIMARY KEY,
    kind         TEXT NOT NULL,
    library_id   TEXT NOT NULL,
    asset_id     TEXT,
    source_path  TEXT,
    target_path  TEXT NOT NULL,
    staging_path TEXT,
    payload_json TEXT,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE INDEX idx_file_intents_created_at ON file_intents(created_at);

CREATE TABLE asset_merges (
    merge_id              TEXT PRIMARY KEY,
    idempotency_key       TEXT UNIQUE,
    keep_asset_id         TEXT NOT NULL,
    merged_asset_ids_json TEXT NOT NULL,
    content_sha256        TEXT NOT NULL,
    library_kind          TEXT NOT NULL,
    result_json           TEXT NOT NULL,
    created_at            TEXT NOT NULL
);
