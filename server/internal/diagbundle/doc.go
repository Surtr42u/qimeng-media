// Package diagbundle 实现客户端自动诊断包的独立磁盘轮转存储与只读检索（BL-DIAG-1）。
//
// 诊断包独立落盘于 <DataDir>/diagnostics/bundles/<bundleId>.json（严禁写入 kv_settings），
// 每次文件操作均经 os.Root 锚定路径边界，并强制 bundleId 字符白名单、单包 256 KiB 上限、
// 最多 100 份 / 总占用 20 MiB 轮转淘汰，以及写入与读取双端全字段 applog.RedactString 脱敏。
package diagbundle
