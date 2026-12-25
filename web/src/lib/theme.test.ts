import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { applyTheme, getThemeChoice, subscribeTheme, toggleTheme } from './theme'

function createDomStub() {
  const classes = new Set<string>(['dark'])
  const storage = new Map<string, string>()
  const metaAttrs = new Map<string, string>()
  const listeners = new Map<string, Set<(event: Event) => void>>()

  const doc = {
    documentElement: {
      classList: {
        contains: (name: string) => classes.has(name),
        toggle: (name: string, force?: boolean) => {
          const next = force === undefined ? !classes.has(name) : force
          if (next) classes.add(name)
          else classes.delete(name)
          return next
        },
      },
    },
    querySelector: () => ({
      setAttribute: (k: string, v: string) => { metaAttrs.set(k, v) },
    }),
  }

  const win = {
    addEventListener: (type: string, fn: (event: Event) => void) => {
      if (!listeners.has(type)) listeners.set(type, new Set())
      listeners.get(type)!.add(fn)
    },
    removeEventListener: (type: string, fn: (event: Event) => void) => {
      listeners.get(type)?.delete(fn)
    },
    dispatchEvent: (event: Event) => {
      listeners.get(event.type)?.forEach(fn => fn(event))
      return true
    },
    matchMedia: () => ({ matches: true }),
  }

  const localStorageStub = {
    getItem: (k: string) => storage.get(k) ?? null,
    setItem: (k: string, v: string) => { storage.set(k, v) },
  }

  return { doc, win, localStorageStub, storage, metaAttrs }
}

describe('theme 双向同步', () => {
  const originalDocument = globalThis.document
  const originalWindow = globalThis.window
  const originalStorage = globalThis.localStorage

  beforeEach(() => {
    const stub = createDomStub()
    vi.stubGlobal('document', stub.doc)
    vi.stubGlobal('window', stub.win)
    vi.stubGlobal('localStorage', stub.localStorageStub)
  })

  afterEach(() => {
    vi.stubGlobal('document', originalDocument)
    vi.stubGlobal('window', originalWindow)
    vi.stubGlobal('localStorage', originalStorage)
  })

  it('applyTheme 与 toggleTheme 实时通知订阅者并同步持久化', () => {
    const seen: string[] = []
    const unsubscribe = subscribeTheme((choice) => seen.push(choice))

    expect(getThemeChoice()).toBe('dark')
    applyTheme('light')
    expect(getThemeChoice()).toBe('light')
    expect(globalThis.localStorage.getItem('qimeng_theme')).toBe('light')

    expect(toggleTheme()).toBe('dark')
    expect(getThemeChoice()).toBe('dark')
    expect(seen).toEqual(['light', 'dark'])

    unsubscribe()
    applyTheme('light')
    expect(seen).toEqual(['light', 'dark'])
  })

  it('跨标签页 storage 事件同步更新主题并通知监听器', () => {
    const seen: string[] = []
    const unsubscribe = subscribeTheme((choice) => seen.push(choice))

    const event = { key: 'qimeng_theme', newValue: 'light' } as StorageEvent
    globalThis.window.dispatchEvent(Object.assign(new Event('storage'), event))

    expect(getThemeChoice()).toBe('light')
    expect(seen).toEqual(['light'])
    unsubscribe()
  })
})
