import { useEffect, useRef, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { toast } from 'sonner'

const COPIED_RESET_MS = 1500

/**
 * 详情页完整文件名行 + 复制。
 *
 * 详情标题（.detail-title）对 COS 资产显示作品名（cosWork），完整文件名
 * （作品编号/组图页码/扩展名）不一定可见；搜索语义按文件名等字段匹配后，
 * 用户需要能在详情核对并复制真实文件名。本组件只做展示与剪贴板动作，
 * 不做任何匹配/编号规则。
 */
export function AssetFileName({ fileName }: { fileName?: string | null }) {
  const [copied, setCopied] = useState(false)
  const [prevName, setPrevName] = useState(fileName)
  const timerRef = useRef<number | null>(null)
  if (prevName !== fileName) {
    setPrevName(fileName)
    setCopied(false)
  }

  useEffect(
    () => () => {
      if (timerRef.current !== null) window.clearTimeout(timerRef.current)
    },
    [],
  )

  const name = fileName?.trim() ?? ''
  if (name === '') return null

  const copy = (): void => {
    const clipboard = navigator.clipboard
    if (!clipboard) {
      toast.error('当前环境不支持剪贴板，请手动选择文件名复制')
      return
    }
    void clipboard
      .writeText(name)
      .then(() => {
        setCopied(true)
        if (timerRef.current !== null) window.clearTimeout(timerRef.current)
        timerRef.current = window.setTimeout(() => {
          timerRef.current = null
          setCopied(false)
        }, COPIED_RESET_MS)
      })
      .catch(() => toast.error('复制文件名失败，请手动选择复制'))
  }

  return (
    <div className="asset-filename">
      <span className="asset-filename__text">{name}</span>
      <button
        type="button"
        className="pill asset-filename__copy"
        onClick={copy}
        title="复制完整文件名"
      >
        {copied ? <Check aria-hidden="true" size={12} /> : <Copy aria-hidden="true" size={12} />}
        <span>{copied ? '已复制' : '复制文件名'}</span>
      </button>
    </div>
  )
}
