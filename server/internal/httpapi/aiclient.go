// aiclient.go：独立 AI 客户端凭据的 Bearer 分支、scope 强制映射与写审计
// （ADR-0057 P1；方案见 docs/AI_PLATFORM_API_GAPS.md）。
//
// 不变量：
//   - 管理员会话行为不变：token 命中 auth_sessions 时完全走旧链路
//     （auth.RequireToken 注入 Principal、401 文案与错误码都不变）。
//   - AI 客户端是受限身份：认证成功后再按 method+path 映射所需 scope；
//     GET/HEAD 兜底 read，写请求未映射一律 403（默认拒绝，不做"未知即放行"）。
//     管理员会话不受 scope 限制。
//   - 审计只覆盖 AI 写请求（含被拒绝的）；管理员请求不写 ai_audit。
//     审计失败不阻断业务，只记录错误日志。
//   - 凭据管理（创建/列表/撤销/轮换）与审计查询走管理员会话专用端点
//     （aiclient_admin.go），AI 客户端即使持有 admin scope 也被拒绝。
//   - 按客户端令牌桶限流：超限 429 RATE_LIMITED + Retry-After；限流是进程内
//     的单实例实现，最终权限仍由 scope 强制。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"qimeng-media/server/internal/aiauth"
	"qimeng-media/server/internal/auth"
)

const (
	// aiAuditWriteTimeout 是审计写库上限：审计是 best-effort，不能拖住已
	// 完成的业务响应，也不能因为审计失败改写响应状态。
	aiAuditWriteTimeout = 3 * time.Second
	// aiRequestIDHeader 允许调用方携带关联 ID（CLI/MCP 可回传自己的请求号），
	// 缺失/超长/含不可打印字符时由服务端生成。
	aiRequestIDHeader = "X-Request-Id"
	// aiRequestIDBytes 是服务端生成 requestId 的随机字节数（hex 后 32 字符）。
	aiRequestIDBytes = 16
)

type preVerifiedAdminKey struct{}

// bearerChain 是 topRouter 默认分支的鉴权链：先管理员会话，再 AI 客户端。
//
// 为什么管理员优先：管理员会话是既有行为，必须逐字节保持（401 文案、
// Principal 注入、限速等都在 auth.RequireToken 内）；AI 凭据只在管理员
// 校验未命中时才尝试，两类身份不会互相升级。管理员命中时通过上下文传递
// 已校验哈希，避免 auth.RequireToken 重复加 RLock 遍历会话切片。
func (s *Server) bearerChain(next http.Handler) http.Handler {
	admin := auth.RequireToken(func(ctx context.Context, tokenHash string) bool {
		if preHash, ok := ctx.Value(preVerifiedAdminKey{}).(string); ok {
			return preHash == tokenHash
		}
		return s.authState.verify(ctx, tokenHash)
	})(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.aiAuth == nil {
			admin.ServeHTTP(w, r)
			return
		}
		token, ok := parseBearerToken(r.Header.Get("Authorization"))
		if !ok {
			// 无 token：交给旧链路保持 401 文案与错误码逐字节一致。
			admin.ServeHTTP(w, r)
			return
		}
		hash := auth.TokenHash(token)
		if s.authState.verify(r.Context(), hash) {
			ctx := context.WithValue(r.Context(), preVerifiedAdminKey{}, hash)
			admin.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		client, ok := s.aiAuth.Authenticate(r.Context(), token)
		if !ok {
			// 无效 token 与管理员 token 无效同文案（不区分身份类型，减少探测面），且免二次校验。
			writeErr(w, http.StatusUnauthorized, codeUnauthorized, "token 无效")
			return
		}
		// 限流在 scope 检查之前：被拒绝的探测请求同样消耗配额，避免用 403
		// 差异做高频枚举。重试时长取整到秒（Retry-After 只接受整数秒）。
		if retryAfter, allowed := s.aiAuth.AllowRequest(client.ID); !allowed {
			seconds := int(retryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			requestID := aiRequestID(r)
			if isAIWriteMethod(r.Method) {
				s.writeAIAudit(r, client.ID, "rate_limited", http.StatusTooManyRequests, requestID)
			}
			writeErr(w, http.StatusTooManyRequests, codeRateLimited, "AI 客户端请求过于频繁，请稍后重试")
			return
		}
		s.serveAIClient(w, r, client, next)
	})
}

// serveAIClient 对已认证的 AI 客户端做 scope 强制与写审计。
func (s *Server) serveAIClient(w http.ResponseWriter, r *http.Request, client aiauth.Client, next http.Handler) {
	scope, action, mapped := requiredAIScope(r.Method, r.URL.Path)
	requestID := aiRequestID(r)
	if !mapped {
		s.denyAIClient(w, r, client, "admin", requestID,
			"该操作未向 AI 客户端开放，需管理员会话")
		return
	}
	if !client.HasScope(scope) {
		s.denyAIClient(w, r, client, action, requestID,
			"AI 客户端缺少所需 scope："+string(scope))
		return
	}
	principal := aiauth.Principal{
		ClientID: client.ID, Label: client.Label,
		Scopes: client.Scopes, DeviceIDs: client.DeviceIDs,
	}
	ctx := aiauth.WithPrincipal(r.Context(), principal)
	// 只包写请求：GET/HEAD 可能是 SSE/大响应，不需要审计状态码捕获，也不
	// 应该用包装 Writer 改变流式语义。
	if !isAIWriteMethod(r.Method) {
		next.ServeHTTP(w, r.WithContext(ctx))
		return
	}
	recorder := &aiStatusRecorder{ResponseWriter: w}
	next.ServeHTTP(recorder, r.WithContext(ctx))
	s.writeAIAudit(r, client.ID, action, recorder.statusCode(), requestID)
}

// denyAIClient 输出统一 403（FORBIDDEN_SCOPE）并补写被拒绝写请求的审计。
func (s *Server) denyAIClient(w http.ResponseWriter, r *http.Request, client aiauth.Client, action, requestID, message string) {
	writeErr(w, http.StatusForbidden, codeForbiddenScope, message)
	if isAIWriteMethod(r.Method) {
		s.writeAIAudit(r, client.ID, action, http.StatusForbidden, requestID)
	}
}

// writeAIAudit 追加 AI 写审计（best-effort：失败只记错误日志，不改响应）。
func (s *Server) writeAIAudit(r *http.Request, clientID, action string, statusCode int, requestID string) {
	if s.aiAuth == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), aiAuditWriteTimeout)
	defer cancel()
	err := s.aiAuth.RecordAudit(ctx, aiauth.AuditEntry{
		ClientID:   clientID,
		Method:     r.Method,
		Path:       r.URL.Path,
		Action:     action,
		StatusCode: statusCode,
		RequestID:  requestID,
	})
	if err != nil {
		s.logger.WarnContext(ctx, "写入 AI 写操作审计失败（不阻断业务）",
			"error", err, "clientId", clientID, "path", r.URL.Path)
	}
}

// requiredAIScope 把 method+path 映射到所需 scope（false = 未映射，AI 拒绝）。
//
// 映射顺序即优先级：具体域先于通用读兜底；写请求没有兜底 scope（默认拒绝，
// 新写入面必须显式接入，避免新增端点被 AI 自动继承）。
func requiredAIScope(method, path string) (aiauth.Scope, string, bool) {
	read := method == http.MethodGet || method == http.MethodHead
	switch {
	// 凭据管理与审计查询只接受管理员会话：连只读也不向 AI 开放（否则 AI
	// 可读他人 token 元信息/审计轨迹）。必须在 read 兜底之前拦截。
	case path == "/api/v1/ai-clients" || strings.HasPrefix(path, "/api/v1/ai-clients/"):
		return "", "", false
	case path == "/api/v1/ai-audit" || strings.HasPrefix(path, "/api/v1/ai-audit/"):
		return "", "", false
	// 管理面运维/配置 GET 仅限管理员会话：metrics 暴露端点×状态码与耗时画像，
	// config/system-status 含宿主机挂载路径与运维敏感面。
	case path == "/metrics" || path == "/api/v1/config" || path == "/api/v1/system/status":
		return "", "", false
	// 已脱敏客户端日志、自动诊断包只读查阅、服务端结构化日志、运行内核诊断（零宿主机路径）及
	// 存量 SHA-256/感知哈希补算进度、视觉相似与重复忽略只读查阅均向 AI read scope 开放（OBS-3/OBS-4/BL-DUP-3/BL-DIAG-1）。
	case (path == "/api/v1/client-logs" ||
		path == "/api/v1/diagnostics/bundles" ||
		strings.HasPrefix(path, "/api/v1/diagnostics/bundles/") ||
		path == "/api/v1/system/logs" ||
		path == "/api/v1/system/diagnostics" ||
		path == "/api/v1/system/hash-backfill" ||
		path == "/api/v1/system/phash-backfill" ||
		path == "/api/v1/duplicates/similar" ||
		path == "/api/v1/duplicates/ignores") && read:
		return aiauth.ScopeRead, "read", true
	// POST /api/v1/client-logs、POST /api/v1/diagnostics/bundles 与 POST/DELETE /api/v1/duplicates/ignores 均不向 AI 写路径开放。
	case path == "/api/v1/client-logs" ||
		path == "/api/v1/diagnostics/bundles" ||
		strings.HasPrefix(path, "/api/v1/diagnostics/bundles/") ||
		path == "/api/v1/duplicates/ignores":
		return "", "", false
	case strings.HasPrefix(path, "/api/v1/backups"):
		return aiauth.ScopeBackupExport, "backup.export", true
	case strings.HasPrefix(path, "/api/v1/research/"):
		return aiauth.ScopeResearch, "research", true
	case path == "/api/v1/authors/merge" && method == http.MethodPost:
		return aiauth.ScopeAuthorDestructive, "author.destructive", true
	case strings.HasPrefix(path, "/api/v1/authors/") && method == http.MethodDelete:
		return aiauth.ScopeAuthorDestructive, "author.destructive", true
	// 作者档案与离线头像缓存写入（PUT /authors/{id}/profile、PUT /authors/{id}/profile/avatar）
	// 均归入 author.write，与既有作者资料写入面同级；GET 读取归入 read。
	case path == "/api/v1/authors" || strings.HasPrefix(path, "/api/v1/authors/"):
		if read {
			return aiauth.ScopeRead, "read", true
		}
		return aiauth.ScopeAuthorWrite, "author.write", true
	case path == "/api/v1/assets/upload" || strings.HasPrefix(path, "/api/v1/uploads"):
		return aiauth.ScopeAssetUpload, "asset.upload", true
	case strings.HasPrefix(path, "/api/v1/assets/") && strings.HasSuffix(path, "/replace") && method == http.MethodPost:
		return aiauth.ScopeAssetUpload, "asset.upload", true
	case strings.HasPrefix(path, "/api/v1/assets/") && strings.HasSuffix(path, "/authors") && method == http.MethodPut:
		return aiauth.ScopeAssetAuthorWrite, "asset.author.write", true
	case path == "/api/v1/assets/batch-organize" && method == http.MethodPost:
		return aiauth.ScopeMediaOrganize, "media.organize", true
	case strings.HasPrefix(path, "/api/v1/assets/") && strings.HasSuffix(path, "/move"):
		return aiauth.ScopeMediaOrganize, "media.organize", true
	// 标签/时间轴子路径的 DELETE 是"解除关联"，不是删除资产本身：必须先于
	// 资产 DELETE 判定，否则持有 asset.write 的客户端无法解绑标签。
	case strings.HasPrefix(path, "/api/v1/assets/") && (strings.Contains(path, "/tags") || strings.Contains(path, "/timeline-tags")):
		if read {
			return aiauth.ScopeRead, "read", true
		}
		return aiauth.ScopeAssetWrite, "asset.write", true
	case strings.HasPrefix(path, "/api/v1/assets/") && method == http.MethodDelete:
		return aiauth.ScopeAssetDelete, "asset.delete", true
	case path == "/api/v1/assets" || strings.HasPrefix(path, "/api/v1/assets/"):
		if read {
			return aiauth.ScopeRead, "read", true
		}
		return aiauth.ScopeAssetWrite, "asset.write", true
	case path == "/api/v1/events/view":
		return aiauth.ScopeAssetWrite, "asset.write", true
	case strings.HasPrefix(path, "/api/v1/trash"):
		if read {
			return aiauth.ScopeRead, "read", true
		}
		if method == http.MethodPost && strings.HasSuffix(path, "/restore") {
			return aiauth.ScopeTrashRestore, "trash.restore", true
		}
		// 永久删除单项或清空回收站：不可逆，单独高风险 scope。
		if method == http.MethodDelete {
			return aiauth.ScopeAssetDelete, "asset.delete", true
		}
		return "", "", false
	case path == "/api/v1/tags":
		if read {
			return aiauth.ScopeRead, "read", true
		}
		if method == http.MethodPost {
			return aiauth.ScopeTagWrite, "tag.write", true
		}
		return "", "", false
	case strings.HasPrefix(path, "/api/v1/tags/"):
		// PATCH / DELETE /api/v1/tags/{tagId} 涉及改树结构、隐标签与删标签池，
		// 维持管理员会话独占，禁止 AI 凭据直接修改或删除标签池（ADR-0060 / T-04）。
		return "", "", false
	case path == "/api/v1/sources/custom" || path == "/api/v1/sources/custom-groups":
		if read {
			return aiauth.ScopeRead, "read", true
		}
		return aiauth.ScopeSourceWrite, "source.write", true
	case path == "/api/v1/libraries" || strings.HasPrefix(path, "/api/v1/libraries/"):
		if read {
			return aiauth.ScopeRead, "read", true
		}
		return aiauth.ScopeLibraryWrite, "library.write", true
	case path == "/api/v1/dirs" && method == http.MethodPost:
		return aiauth.ScopeMediaOrganize, "media.organize", true
	}
	if read {
		return aiauth.ScopeRead, "read", true
	}
	return "", "", false
}

// isAIWriteMethod 把非 GET/HEAD 请求视为写请求（需要 scope 强制与审计）。
func isAIWriteMethod(method string) bool {
	return method != http.MethodGet && method != http.MethodHead
}

// aiStatusRecorder 捕获 handler 写出的状态码（审计用）；只记录首个状态码，
// 非显式 WriteHeader 的写操作按 200 计。
type aiStatusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *aiStatusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *aiStatusRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(data)
}

func (r *aiStatusRecorder) statusCode() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}

// aiRequestID 取调用方关联 ID（有界、可打印 ASCII），否则生成随机 ID。
func aiRequestID(r *http.Request) string {
	if value := strings.TrimSpace(r.Header.Get(aiRequestIDHeader)); value != "" &&
		len([]rune(value)) <= aiauth.MaxAuditRequestIDRunes && printableASCII(value) {
		return value
	}
	buf := make([]byte, aiRequestIDBytes)
	if _, err := rand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	// crypto/rand 失败极罕见且审计不能阻断请求：回退到时间戳（无安全语义）。
	return fmt.Sprintf("req-%d", time.Now().UnixNano())
}

// printableASCII 限制审计关联 ID 只含可打印 ASCII，避免日志注入/不可见字符。
func printableASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] > 0x7e {
			return false
		}
	}
	return true
}

// parseBearerToken 解析 Authorization 头（scheme 大小写容错，语义与
// auth 包内部 helper 一致）。鉴权分流必须在本包先解析一次，故不能复用
// auth 包未导出函数；auth 包的 401 文案/错误码仍是唯一响应出口。
func parseBearerToken(header string) (string, bool) {
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	if token == "" {
		return "", false
	}
	return token, true
}
