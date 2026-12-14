// Package applog 提供服务端结构化 JSON 日志脱敏、按日/按体积轮转落盘、
// 内存有界环形缓冲查询与最近错误/慢请求窗口统计（OBS-4），并向 clientlogs
// 共享同一套敏感信息脱敏规则（OBS-3）。
//
// 边界约定（ARCHITECTURE §5）：本包仅依赖 Go 标准库，不反向依赖 httpapi、
// store 或业务包；不向任何查询返回宿主机绝对路径、凭据或设备序列号。
package applog
