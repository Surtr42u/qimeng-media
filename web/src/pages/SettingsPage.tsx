import { useSyncExternalStore } from 'react'
import { Link } from 'react-router'
import { LogOut, Moon, Sun } from 'lucide-react'
import { toast } from 'sonner'
import { batchFailureReason } from '@/lib/batch'
import type { RecommendMode } from '@/api/generated'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { Switch } from '@/components/ui/switch'
import { ManageUnsavedGuard } from '@/components/manage/ManageUnsavedGuard'
import { CONFIG_BOUNDS } from '@/hooks/use-config'
import { useConfigForm } from '@/hooks/use-config-form'
import { usePrefs, useSavePrefs } from '@/hooks/use-prefs'
import { useAuthLogout } from '@/hooks/use-session'
import { RECOMMEND_MODES, resolveRecommendMode } from '@/lib/recommend-modes'
import { applyTheme, getThemeChoice, subscribeTheme, type ThemeChoice } from '@/lib/theme'

const THEME_OPTIONS = [
  { value: 'dark' as ThemeChoice, label: '深色', icon: <Moon aria-hidden="true" /> },
  { value: 'light' as ThemeChoice, label: '浅色', icon: <Sun aria-hidden="true" /> },
] as const

/** 设置页只渲染配置与触发动作；草稿修订和提交快照由 useConfigForm 持有。 */

export default function SettingsPage() {
  const { data } = usePrefs()
  const savePrefs = useSavePrefs()
  // 登出（ADR-0021 多会话）：吊销本设备会话后清本地态，AuthGate 切回登录门禁
  const logout = useAuthLogout()
  const themeChoice = useSyncExternalStore<ThemeChoice>(
    subscribeTheme,
    getThemeChoice,
    () => 'dark',
  )

  const { cfg, isPending, save, setScan, setAutoAccept, canChangeMode, setAutomatic, dirty } = useConfigForm()

  // 作者总表镜像卡与通用来源词表卡已迁往「数据管理 → 上传文件」（组件 =
  // components/manage/AuthorMirrorCard.tsx / SourceVocabularyCard.tsx，零逻辑改动）

  // 当前生效模式 = 服务端 mode（缺省或旧格式统一回落 'smart'），点击卡片立即 PUT { mode }
  const activeMode = resolveRecommendMode(data)

  const applyMode = (mode: RecommendMode): void => {
    savePrefs.mutate(mode, {
      onSuccess: () => toast.success('推荐模式已保存'),
      onError: (err) =>
        toast.error(`推荐模式保存失败：${batchFailureReason(err)}`),
    })
  }

  return (
    <div className="page" id="page-settings">
      <div className="page-head"><h1>设置</h1><p>调整浏览体验与媒体库行为</p></div>
      <ManageUnsavedGuard dirty={dirty} description="设置仍有未保存的修改或正在保存。请等待保存成功后离开；放弃离开会丢弃未保存草稿。" />
      <div className="settings-content">
        <div className="settings-card" id="settings-library">
          <h3>扫描</h3>
          <p>媒体库扫描并发 · 保存后用于后续扫描</p>
          <div className="settings-grid">
            <div className="settings-field">
              <span>扫描并发数</span>
              <span className="settings-switch">
                <Switch checked={cfg.scan.workers === 0} disabled={!canChangeMode} onCheckedChange={setAutomatic} aria-label="自动调整扫描并发" />自动调整
              </span>
              {cfg.scan.workers !== 0 && <input
                id="scan-workers"
                aria-label="扫描并发数"
                type="number"
                min={1}
                max={CONFIG_BOUNDS.workers.max}
                step={1}
                value={cfg.scan.workers}
                onChange={(e) => setScan('workers', e.target.value)}
              />}
              <small>切换模式立即保存；手动数量修改后点“保存设置”。自动按CPU与可用内存分配。</small>
              {isPending && <small role="status">正在保存，请稍候…</small>}
            </div>
            <label className="settings-field settings-field--reserved">
              <span className="settings-reserved-label">
                缩略图长边
                <em className="settings-reserved-tag">预留 · 暂不生效</em>
              </span>
              <input
                type="number"
                min={CONFIG_BOUNDS.thumbEdge.min}
                max={CONFIG_BOUNDS.thumbEdge.max}
                step={1}
                value={cfg.scan.thumbEdge}
                onChange={(e) => setScan('thumbEdge', e.target.value)}
              />
              <small>{CONFIG_BOUNDS.thumbEdge.min}–{CONFIG_BOUNDS.thumbEdge.max} px · 仅保留配置项，当前版本不改变生成尺寸</small>
            </label>
          </div>
        </div>
        <div className="settings-card">
          <h3>上传</h3>
          <p>客户端上传行为约束 · 保存即生效</p>
          <p>不设单文件大小上限；保留类型、路径、可用空间与暂存总预算检查</p>
          <label className="settings-switch">
            {/* radix Switch 接管行为（Space 切换/aria-checked/焦点环），滑块视觉走
                .settings-switch-track（复刻原隐藏 checkbox+<i>）；label 文字点击仍联动 */}
            <Switch
              checked={cfg.upload.autoAccept}
              onCheckedChange={setAutoAccept}
            />
            <span>自动接收上传</span>
          </label>
        </div>
        <div className="settings-card">
          <h3>来源与镜像</h3>
          <p>维护常用获取渠道，或将作者总表单向导出到服务器本地 TXT。</p>
          <div className="settings-options"><Link className="pill" to="/app/authors">编辑作者资料</Link><Link className="pill" to="/app/maintenance/files/upload">维护来源与镜像</Link></div>
        </div>
        <div className="settings-preferences" id="settings-preferences">
          <div className="settings-card">
            <h3>界面</h3>
            <p>外观与主题</p>
            <div className="settings-theme-row">
              <span>主题模式</span>
              <SegmentedControl<ThemeChoice>
                size="sm"
                role="radiogroup"
                ariaLabel="主题模式"
                value={themeChoice}
                onChange={(next) => applyTheme(next)}
                options={THEME_OPTIONS}
              />
            </div>
            <small className="settings-theme-hint">默认深色 · 切换即时生效并自动记忆，也可点击侧栏月亮按钮同步切换</small>
          </div>
          <div className="settings-preference-column">
            <div className="settings-card">
              <h3>推荐模式</h3>
              <p>选择首页推荐流的动态自适应策略，点击卡片立即保存生效</p>
              <div className="recommend-mode-grid" role="group" aria-label="推荐模式">
                {RECOMMEND_MODES.map((item) => {
                  const active = activeMode === item.mode
                  return (
                    <button
                      key={item.mode}
                      type="button"
                      className={`recommend-mode-card${active ? ' active' : ''}`}
                      aria-pressed={active}
                      disabled={savePrefs.isPending}
                      onClick={() => applyMode(item.mode)}
                    >
                      <span className="recommend-mode-head">
                        <strong>{item.title}</strong>
                        {item.badge ? <em className="recommend-mode-badge">{item.badge}</em> : null}
                      </span>
                      <span className="recommend-mode-desc">{item.description}</span>
                    </button>
                  )
                })}
              </div>
            </div>
            <div className="settings-actions" role="group" aria-label="设置操作">
              <span className="save-tip" role="status">{isPending ? '正在保存…' : dirty ? '有未保存的修改' : '修改后保存'}</span>
              <button
                className="save-btn"
                type="button"
                disabled={isPending}
                onClick={save}
              >
                {isPending ? '保存中…' : '保存设置'}
              </button>
              <span className="settings-actions-divider" aria-hidden="true" />
              <button
                className="settings-logout-btn"
                type="button"
                disabled={logout.isPending}
                onClick={() => logout.mutate()}
              >
                <LogOut aria-hidden="true" />
                {logout.isPending ? '登出中…' : '退出登录'}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}
