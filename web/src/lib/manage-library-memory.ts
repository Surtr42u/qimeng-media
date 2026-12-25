/**
 * 上传入库 ↔ 浏览整理 工作台共享最近选中媒体库 ID（sessionStorage 会话级记忆）。
 * 浏览器隐私模式/受限环境抛异常时静默降级为空串，不阻断页面交互。
 */

const LAST_LIBRARY_KEY = 'qimeng_manage_last_library_id'

export function readLastLibraryId(): string {
  try {
    return sessionStorage.getItem(LAST_LIBRARY_KEY) ?? ''
  } catch {
    return ''
  }
}

export function writeLastLibraryId(libraryId: string): void {
  try {
    if (libraryId) sessionStorage.setItem(LAST_LIBRARY_KEY, libraryId)
    else sessionStorage.removeItem(LAST_LIBRARY_KEY)
  } catch {
    // 忽略受限存储异常
  }
}
