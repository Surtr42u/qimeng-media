package httpapi

import (
	"net/http"

	"qimeng-media/server/internal/httpapi/gen"
)

// GetInstance 匿名只读服务实例身份端点（GET /api/v1/instance，security: []）。
//
// 供客户端在保存服务器地址或 LAN/Tailscale 主备切换前核对目标实例身份
// （Phase 3 D-07）。仅返回持久化在 kv_settings.instance_id 的随机标识与
// 构建版本，严禁暴露内网 IP、文件路径、库名或其他敏感信息；响应头固定
// Cache-Control: no-store，禁止缓存陈旧实例信息。
func (s *Server) GetInstance(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, gen.InstanceInfo{
		InstanceId: s.instanceID,
		Version:    s.version,
	})
}
