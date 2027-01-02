import { useEffect, useRef, useState } from 'react'
import { useCreatorAvatar } from '@/hooks/use-creator-profile'

type VisibilityListener = (visible: boolean) => void

let sharedObserver: IntersectionObserver | null = null
const visibilityListeners = new Map<Element, VisibilityListener>()

function observeAvatar(el: Element, listener: VisibilityListener): () => void {
  if (typeof IntersectionObserver === 'undefined') return () => {}
  if (!sharedObserver) {
    sharedObserver = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          visibilityListeners.get(entry.target)?.(entry.isIntersecting)
        }
      },
      { rootMargin: '80px' },
    )
  }
  visibilityListeners.set(el, listener)
  sharedObserver.observe(el)
  return () => {
    visibilityListeners.delete(el)
    sharedObserver?.unobserve(el)
    if (visibilityListeners.size === 0 && sharedObserver) {
      sharedObserver.disconnect()
      sharedObserver = null
    }
  }
}

function AvatarImage({ authorId, initial }: { authorId: string; initial: string }) {
  const image = useCreatorAvatar(authorId)
  return <>{initial}{image && <img key={image} src={image} alt="" decoding="async" onError={event => { event.currentTarget.hidden = true }} />}</>
}

/** 仅为视口附近的作者挂载图片查询；共享单一 IntersectionObserver 降低大列表开销。 */
export function AuthorAvatar({ authorId, name }: { authorId: string; name: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === 'undefined')
  const initial = Array.from(name)[0] ?? '作'
  useEffect(() => {
    const el = ref.current
    if (!el) return
    return observeAvatar(el, setVisible)
  }, [])
  return <span ref={ref} className="author-avatar" aria-hidden="true">
    {visible && authorId ? <AvatarImage authorId={authorId} initial={initial} /> : initial}
  </span>
}
