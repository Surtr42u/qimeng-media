import { useNavigate } from 'react-router'
import { SegmentedControl } from '@/components/ui/segmented-control'
import {
  MAINTENANCE_FILES_BROWSER_PATH,
  MAINTENANCE_UPLOAD_PATH,
} from '@/lib/route-keys'

const WORKBENCH_OPTIONS = [
  { value: 'upload', label: '上传入库' },
  { value: 'browse', label: '浏览整理' },
] as const

/** 上传入库 / 浏览整理 统一工作台切换胶囊（共享 sessionStorage 媒体库记忆）。 */
export function ManageWorkbenchTabs({ active }: { active: 'upload' | 'browse' }) {
  const navigate = useNavigate()
  return (
    <SegmentedControl
      size="sm"
      role="group"
      ariaLabel="文件工作台"
      options={WORKBENCH_OPTIONS}
      value={active}
      onChange={(next) => {
        navigate(next === 'upload' ? MAINTENANCE_UPLOAD_PATH : MAINTENANCE_FILES_BROWSER_PATH)
      }}
    />
  )
}
