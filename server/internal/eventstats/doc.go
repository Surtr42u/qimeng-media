// Package eventstats 编排浏览事件写入与日物化表事务重建；仅依赖 store/stats，
// 不感知 HTTP。实时上报同事务写入 view_events 并累加 asset_daily_stats，
// 恢复只扫描单资产，管理重建从持写锁后读取全站。
package eventstats
