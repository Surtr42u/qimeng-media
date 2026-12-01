import { FolderOpen } from 'lucide-react'
import { toast } from 'sonner'
import { useMaintenanceFolder } from '@/hooks/use-maintenance-folder'
import { batchFailureReason } from '@/lib/batch'

/** 维护目录卡：授权浏览器本地目录供作者 TXT 读取与上传原件归档。 */
export function MaintenanceFolderCard() {
  const { root, choose, supported, loadError } = useMaintenanceFolder()
  return <section className="rank-card maintenance-folder-card" aria-label="维护根目录">
    <div className="rank-head"><h3><FolderOpen aria-hidden="true" /> 维护根目录</h3><span className="rank-note">电脑本地目录</span></div>
    <p>{root?.name ?? '选择一个文件夹，统一读取作者 TXT 清单并保存上传原件副本。'}</p>
    <div className="maintenance-folder-layout">
      <span>当前/作者资料 <small>作者总表.txt 与作者片段清单（供下方 TXT 导入读取）</small></span>
      <span>上传归档 <small>按库及目标目录保存上传原件副本</small></span>
    </div>
    {supported ? <button type="button" className="pill" disabled={choose.isPending} onClick={() => choose.mutate(undefined, {
      onSuccess: () => toast.success('维护目录已设置'),
      onError: error => { if (!(error instanceof DOMException && error.name === 'AbortError')) toast.error(batchFailureReason(error)) },
    })}>{choose.isPending ? '正在准备目录…' : root ? '更换维护根目录' : '选择维护根目录'}</button>
      : <p className="rank-note">当前浏览器未提供目录读写，可使用下方文件导入与导出。支持目录授权的浏览器可开启本地维护目录。</p>}
    {loadError != null && <p role="alert">目录记录读取失败，可重新选择目录。{batchFailureReason(loadError)}</p>}
    {choose.isError && <p role="alert">目录绑定失败。{batchFailureReason(choose.error)}</p>}
    <p className="rank-note">数据库定期热备与快照恢复由服务端统一维护（SQLite 快照与 restore-snapshot CLI），不经浏览器导出便携备份。</p>
  </section>
}
