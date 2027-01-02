import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { ArrowDown, ArrowUp, CheckCircle2, ChevronRight, CopyCheck, Cpu, FileWarning, FolderSearch, HardDrive, Image as ImageIcon, MemoryStick, Server, Trash2, Upload, Wrench } from 'lucide-react'
import type { useMaintenanceMonitor } from '@/hooks/use-maintenance-monitor'
import { formatBytes } from '@/lib/format'
import { MAINTENANCE_DUPLICATES_PATH, MAINTENANCE_FILES_PATH, MAINTENANCE_UPLOAD_PATH, MAINTENANCE_STORAGE_PATH, MAINTENANCE_LOGS_PATH, MAINTENANCE_TRASH_PATH } from '@/lib/route-keys'
import { serviceUploadPath } from '@/lib/manage-origin'

type Monitor = ReturnType<typeof useMaintenanceMonitor>
const GAUGE_CIRC = 2 * Math.PI * 44
const SPARKLINE_WIDTH = 240
const SPARKLINE_HEIGHT = 54
const SPARKLINE_TOP_PAD = 8

function CardHeading({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return <div className="monitor-card-head">{icon}<h3>{children}</h3></div>
}

export function ResourceBar({ value, label, secondary = false }: { value: number | null; label: string; secondary?: boolean }) {
  return <div className={`monitor-bar${secondary ? ' monitor-bar--secondary' : ''}`} role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={value ?? undefined} aria-valuetext={value == null ? '暂无读数' : `${value.toFixed(1)}%`}>
    <i style={{ width: `${value ?? 0}%` }} />
  </div>
}

function TrafficSparkline({ points, direction, color }: { points: Monitor['points']; direction: 'rx' | 'tx'; color: string }) {
  if (points.length === 0) return null
  const firstAt = points[0].at
  const lastAt = points[points.length - 1].at
  const spanX = Math.max(1, lastAt - firstAt)
  const maxY = Math.max(1, ...points.map(point => point[direction]))
  const plotH = SPARKLINE_HEIGHT - SPARKLINE_TOP_PAD
  const coords = points.map((point, idx) => {
    const x = points.length === 1 ? (idx === 0 ? SPARKLINE_WIDTH : 0) : ((point.at - firstAt) / spanX) * SPARKLINE_WIDTH
    const y = SPARKLINE_HEIGHT - (point[direction] / maxY) * plotH
    return `${x.toFixed(1)},${y.toFixed(1)}`
  })
  if (points.length === 1) {
    const y = SPARKLINE_HEIGHT - (points[0][direction] / maxY) * plotH
    return (
      <svg className="monitor-sparkline-svg" viewBox={`0 0 ${SPARKLINE_WIDTH} ${SPARKLINE_HEIGHT}`} preserveAspectRatio="none" width="100%" height="100%">
        <circle cx={SPARKLINE_WIDTH} cy={y.toFixed(1)} r={2.5} fill={color} />
      </svg>
    )
  }
  const linePoints = coords.join(' ')
  const areaPath = `M0,${SPARKLINE_HEIGHT} L${coords.join(' L')} L${SPARKLINE_WIDTH},${SPARKLINE_HEIGHT} Z`
  return (
    <svg className="monitor-sparkline-svg" viewBox={`0 0 ${SPARKLINE_WIDTH} ${SPARKLINE_HEIGHT}`} preserveAspectRatio="none" width="100%" height="100%">
      <path d={areaPath} fill={color} fillOpacity={0.1} />
      <polyline points={linePoints} fill="none" stroke={color} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

function TrafficCard({ traffic, points }: { traffic: Monitor['traffic'][number]; points: Monitor['points'] }) {
  const receive = traffic.direction === 'rx'
  const color = receive ? 'var(--qm-chart-1)' : 'var(--qm-chart-2)'
  return <section className={`chart-card monitor-traffic monitor-traffic--${traffic.direction}`} aria-label={traffic.label}>
    <CardHeading icon={receive ? <ArrowDown aria-hidden="true" /> : <ArrowUp aria-hidden="true" />}>{traffic.label}</CardHeading>
    <div className={`monitor-value${traffic.value == null ? ' monitor-value--waiting' : ''}`}>{traffic.value ?? traffic.waiting}{traffic.value && <small>/s</small>}</div>
    <p>近 2 分钟峰值 {traffic.peak}</p>
    <div className="monitor-sparkline" aria-hidden="true">
      <TrafficSparkline points={points} direction={traffic.direction} color={color} />
    </div>
    <p className="monitor-footnote" title="影库服务收发的HTTP正文；重启后重新累计">本服务累计 {traffic.cumulative == null ? '—' : formatBytes(traffic.cumulative)}</p>
  </section>
}

function isBackfillReady(view: { percent: number | null; stateLabel: string; running?: boolean }): boolean {
  return view.percent === 100 && !view.running && (view.stateLabel === '已完成' || view.stateLabel === '暂无资产')
}

export function MaintenanceOverview({
  monitor,
  trashLabel,
  logsLabel,
  trashCount = 0,
  trashError = false,
  logsCount = 0,
  logsError = false,
}: {
  monitor: Monitor
  trashLabel: string
  logsLabel: string
  trashCount?: number
  trashError?: boolean
  logsCount?: number
  logsError?: boolean
}) {
  const { resources, hashBackfill, phashBackfill } = monitor
  const hashReady = isBackfillReady(hashBackfill)
  const phashReady = isBackfillReady(phashBackfill)
  return <>
    <div className="monitor-grid">
      <section className="chart-card monitor-server monitor-span-2">
        <CardHeading icon={<Server aria-hidden="true" />}>服务端运行时长</CardHeading>
        <div className="monitor-value monitor-uptime">{resources.uptime}</div>
        <p>当前连接的服务器 · {resources.version}</p>
        <div className="monitor-server-meta">
          <div><span>状态更新</span><strong className={monitor.isError ? 'monitor-update--error' : ''}>{monitor.stateLabel}</strong></div>
          <div><span>采样范围</span><strong>系统资源 / 影库服务流量</strong></div>
        </div>
      </section>
      {monitor.traffic.map(traffic => <TrafficCard key={traffic.direction} traffic={traffic} points={monitor.points} />)}
      <section className="chart-card monitor-cpu">
        <CardHeading icon={<Cpu aria-hidden="true" />}>处理器</CardHeading>
        <div className="monitor-resource">
          <div className="monitor-gauge">
            <svg viewBox="0 0 100 100" aria-hidden="true"><circle cx="50" cy="50" r="44" className="monitor-gauge-track" /><circle cx="50" cy="50" r="44" className="monitor-gauge-fill" strokeDasharray={`${Math.min(100, Math.max(0, resources.cpu ?? 0)) * GAUGE_CIRC / 100} ${GAUGE_CIRC}`} /></svg>
            <strong>{resources.cpu == null ? '—' : `${resources.cpu.toFixed(0)}%`}</strong>
          </div>
          <div><p>CPU 使用率</p><p className="monitor-muted">整体负载</p></div>
        </div>
      </section>
      <section className="chart-card monitor-memory">
        <CardHeading icon={<MemoryStick aria-hidden="true" />}>系统内存</CardHeading>
        <div className="monitor-value">{resources.memory == null ? '—' : <>{resources.memory.toFixed(1)}<small>%</small></>}</div>
        <ResourceBar value={resources.memory} label="系统内存使用率" secondary />
        <p>{resources.memoryCaption}</p>
      </section>
      <section className="chart-card monitor-storage monitor-span-2">
        <CardHeading icon={<HardDrive aria-hidden="true" />}>存储空间</CardHeading>
        <div className="monitor-row"><span>监控目录容量合计</span><strong>{resources.diskPercent == null ? '—' : `${resources.diskPercent.toFixed(1)}% 已用`}</strong></div>
        <ResourceBar value={resources.diskPercent} label="存储使用率" />
        <p>{resources.diskCaption} · 约 {resources.diskFree} 可用</p>
        <Link className="monitor-storage-link" to={MAINTENANCE_STORAGE_PATH}>查看存储明细 <span>{resources.disks.length} 项</span><ChevronRight aria-hidden="true" /></Link>
      </section>
      {hashReady ? (
        <section className="chart-card monitor-backfill-ready monitor-span-2" aria-label="SHA-256 指纹补算">
          <CheckCircle2 aria-hidden="true" />
          <div className="monitor-backfill-ready__copy">
            <strong>SHA-256 内容指纹</strong>
            <span>{hashBackfill.caption}</span>
          </div>
          <span className="monitor-ready-badge">{hashBackfill.stateLabel}</span>
        </section>
      ) : (
        <section className="chart-card monitor-hash-backfill monitor-span-2" aria-label="SHA-256 指纹补算">
          <CardHeading icon={<CopyCheck aria-hidden="true" />}>内容指纹补算（SHA-256）</CardHeading>
          <div className="monitor-row">
            <span>{hashBackfill.stateLabel} · 限速 {hashBackfill.rateLabel}</span>
            <strong>{hashBackfill.percentLabel}</strong>
          </div>
          <ResourceBar value={hashBackfill.percent} label="SHA-256 指纹补算进度" />
          <p className="monitor-muted">{hashBackfill.caption}</p>
        </section>
      )}
      {phashReady ? (
        <section className="chart-card monitor-backfill-ready monitor-span-2" aria-label="感知哈希补算">
          <CheckCircle2 aria-hidden="true" />
          <div className="monitor-backfill-ready__copy">
            <strong>感知哈希（dHash/pHash）</strong>
            <span>{phashBackfill.caption}</span>
          </div>
          <span className="monitor-ready-badge">{phashBackfill.stateLabel}</span>
        </section>
      ) : (
        <section className="chart-card monitor-phash-backfill monitor-span-2" aria-label="感知哈希补算">
          <CardHeading icon={<ImageIcon aria-hidden="true" />}>感知哈希补算（dHash/pHash）</CardHeading>
          <div className="monitor-row">
            <span>{phashBackfill.stateLabel} · 算法 {phashBackfill.algoLabel}</span>
            <strong>{phashBackfill.percentLabel}</strong>
          </div>
          <ResourceBar value={phashBackfill.percent} label="感知哈希补算进度" secondary />
          <p className="monitor-muted">{phashBackfill.caption}</p>
        </section>
      )}
      <section className="chart-card monitor-workbench monitor-span-full" aria-label="维护快捷工作台">
        <div className="monitor-workbench-head">
          <CardHeading icon={<Wrench aria-hidden="true" />}>维护快捷工作台</CardHeading>
          <span className="monitor-muted">数据管理、入库上传、体检与异常排查</span>
        </div>
        <div className="monitor-shortcuts monitor-shortcuts--workbench">
          <Link className="monitor-shortcut" to={MAINTENANCE_FILES_PATH}>
            <FolderSearch aria-hidden="true" />
            <span><strong>数据管理</strong><small>目录、注册与扫描</small></span>
            <ChevronRight aria-hidden="true" />
          </Link>
          <Link className="monitor-shortcut" to={serviceUploadPath(MAINTENANCE_UPLOAD_PATH)}>
            <Upload aria-hidden="true" />
            <span><strong>上传文件</strong><small>指定作者与来源</small></span>
            <ChevronRight aria-hidden="true" />
          </Link>
          <Link className="monitor-shortcut" to={serviceUploadPath(MAINTENANCE_DUPLICATES_PATH)}>
            <CopyCheck aria-hidden="true" />
            <span><strong>重复文件体检</strong><small>指纹查重合并与相似图审阅</small></span>
            <ChevronRight aria-hidden="true" />
          </Link>
          <Link className="monitor-shortcut" to={MAINTENANCE_TRASH_PATH}>
            <Trash2 aria-hidden="true" />
            <span>
              <strong className="monitor-shortcut-title">
                回收站
                {trashError ? (
                  <em className="monitor-shortcut-badge is-danger">异常</em>
                ) : trashCount > 0 ? (
                  <em className="monitor-shortcut-badge is-warn">{trashCount}</em>
                ) : null}
              </strong>
              <small>{trashLabel}</small>
            </span>
            <ChevronRight aria-hidden="true" />
          </Link>
          <Link className="monitor-shortcut" to={MAINTENANCE_LOGS_PATH}>
            <FileWarning aria-hidden="true" />
            <span>
              <strong className="monitor-shortcut-title">
                客户端异常
                {logsError ? (
                  <em className="monitor-shortcut-badge is-danger">异常</em>
                ) : logsCount > 0 ? (
                  <em className="monitor-shortcut-badge is-danger">{logsCount}</em>
                ) : null}
              </strong>
              <small>{logsLabel}</small>
            </span>
            <ChevronRight aria-hidden="true" />
          </Link>
        </div>
      </section>
    </div>
  </>
}
