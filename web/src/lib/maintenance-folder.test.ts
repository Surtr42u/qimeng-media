import { describe, expect, it, vi } from 'vitest'
import {
  chooseMaintenanceFolder,
  maintenanceFolderSupported,
  readMaintenanceTxt,
  safeMaintenanceName,
  type MaintenanceDirectory,
} from './maintenance-folder'

// 维护目录选择只依赖 IndexedDB 句柄持久化；测试用内存桩替身，不碰真实浏览器存储。
vi.mock('@/lib/idb', () => ({
  openDatabase: async () => ({ close: () => undefined }),
  runTx: async (
    _db: unknown,
    _store: unknown,
    _mode: unknown,
    run: (store: { put: () => void; get: () => undefined }) => unknown,
  ) => run({ put: () => undefined, get: () => undefined }),
}))

class MemoryDirectory {
  files = new Map<string, Blob | string>()
  directories = new Map<string, MemoryDirectory>()
  async requestPermission(): Promise<PermissionState> { return 'granted' }
  async queryPermission(): Promise<PermissionState> { return 'granted' }
  async getDirectoryHandle(name: string, options?: { create?: boolean }): Promise<MemoryDirectory> {
    if (!this.directories.has(name)) {
      if (!options?.create) throw new DOMException('missing', 'NotFoundError')
      this.directories.set(name, new MemoryDirectory())
    }
    return this.directories.get(name)!
  }
  async getFileHandle(name: string, options?: { create?: boolean }) {
    const files = this.files
    if (!options?.create && !files.has(name)) throw new DOMException('missing', 'NotFoundError')
    return {
      name,
      kind: 'file' as const,
      createWritable: async () => ({
        write: async (content: Blob | string) => { files.set(name, content) },
        close: async () => undefined,
        abort: async () => undefined,
      }),
      getFile: async () => new File([files.get(name) ?? new Blob()], name),
    }
  }
  async *values(): AsyncIterable<FileSystemHandle> {
    for (const [name, content] of this.files) {
      yield { name, kind: 'file', getFile: async () => new File([content], name) } as unknown as FileSystemFileHandle
    }
  }
  handle(): MaintenanceDirectory { return this as unknown as MaintenanceDirectory }
}

describe('维护目录', () => {
  it('选择目录时创建当前作者资料、上传归档与目录说明', async () => {
    const root = new MemoryDirectory()
    const scope = globalThis as unknown as Record<string, unknown>
    const previousWindow = scope.window
    const previousLocation = scope.location
    scope.window = { showDirectoryPicker: async () => root }
    scope.location = { origin: 'http://test.invalid' }
    try {
      expect(maintenanceFolderSupported()).toBe(true)
      await chooseMaintenanceFolder()
      const current = await root.getDirectoryHandle('当前')
      expect(current.directories.has('作者资料')).toBe(true)
      expect(root.directories.has('上传归档')).toBe(true)
      expect(String(root.files.get('目录说明.md'))).toContain('上传归档')
    } finally {
      scope.window = previousWindow
      scope.location = previousLocation
    }
  })

  it('按索引或目录扫描读取当前作者资料 TXT，跳过旧代后缀文件', async () => {
    const root = new MemoryDirectory()
    const current = await root.getDirectoryHandle('当前', { create: true })
    const authors = await current.getDirectoryHandle('作者资料', { create: true })
    authors.files.set('作者总表.txt', '1  Synthetic\n')
    authors.files.set('作者总表（上次）.txt', 'older')
    authors.files.set('作者总表（上上次）.txt', 'oldest')
    authors.files.set('notes.md', 'ignored')

    const unindexed = await readMaintenanceTxt(root.handle())
    expect(unindexed.map(file => file.name)).toEqual(['作者总表.txt'])

    authors.files.set('extra.txt', '2  Extra\n')
    authors.files.set('作者片段索引.json', JSON.stringify(['作者总表.txt']))
    const indexed = await readMaintenanceTxt(root.handle())
    expect(indexed.map(file => file.name)).toEqual(['作者总表.txt'])
  })

  it('未建索引扫描 TXT 目录时按文件名自然序排列并做确定性 tie-break', async () => {
    const root = new MemoryDirectory()
    const current = await root.getDirectoryHandle('当前', { create: true })
    const authors = await current.getDirectoryHandle('作者资料', { create: true })
    for (const name of ['part10.txt', 'part2.txt', 'part1.txt', '1.txt', '01.txt', 'a10.txt', 'A2.txt', 'a2.txt', '朱诺 10.txt', '朱诺 2.txt']) {
      authors.files.set(name, '1  Synthetic\n')
    }

    const files = await readMaintenanceTxt(root.handle())
    expect(files.map(file => file.name)).toEqual([
      '01.txt',
      '1.txt',
      'A2.txt',
      'a2.txt',
      'a10.txt',
      'part1.txt',
      'part2.txt',
      'part10.txt',
      '朱诺 2.txt',
      '朱诺 10.txt',
    ])
  })

  it('当前作者资料为空时回退只读读取旧平铺作者资料目录', async () => {
    const root = new MemoryDirectory()
    const legacyAuthors = await root.getDirectoryHandle('作者资料', { create: true })
    legacyAuthors.files.set('作者总表.txt', 'legacy current')
    legacyAuthors.files.set('作者总表（上次）.txt', 'legacy previous')

    const files = await readMaintenanceTxt(root.handle())
    expect(files.map(file => file.name)).toEqual(['作者总表.txt'])
    expect(await files[0].text()).toBe('legacy current')
  })

  it('拒绝非法索引条目与不安全文件名', async () => {
    const root = new MemoryDirectory()
    const current = await root.getDirectoryHandle('当前', { create: true })
    const authors = await current.getDirectoryHandle('作者资料', { create: true })
    authors.files.set('作者片段索引.json', JSON.stringify(['../escape.txt']))
    await expect(readMaintenanceTxt(root.handle())).rejects.toThrow('索引格式不合法')

    expect(safeMaintenanceName('')).toBe(false)
    expect(safeMaintenanceName('.')).toBe(false)
    expect(safeMaintenanceName('..')).toBe(false)
    expect(safeMaintenanceName('a/b.txt')).toBe(false)
    expect(safeMaintenanceName('a\\b.txt')).toBe(false)
    expect(safeMaintenanceName('a:b.txt')).toBe(false)
    expect(safeMaintenanceName('正常作者清单.txt')).toBe(true)
  })
})
