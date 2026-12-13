import { openDatabase, runTx } from '@/lib/idb'

/**
 * 浏览器本地维护目录管理（File System Access API）：
 * - `当前/作者资料/`：供作者 TXT 导入读取（支持 `作者片段索引.json` 或扫描 `.txt`，兼容旧平铺 `作者资料/`）
 * - `上传归档/`：供上传完成后保存本地原件副本（见 `upload-archive.ts`）
 *
 * 目录句柄经 IndexedDB 按 origin 持久化；权限校验在用户动作内触发。
 * 服务端数据库热备与快照恢复由服务端本地快照与 `restore-snapshot` CLI 统一维护。
 */

export type MaintenanceDirectory = FileSystemDirectoryHandle & {
  requestPermission(options: { mode: 'readwrite' }): Promise<PermissionState>
  queryPermission(options: { mode: 'readwrite' }): Promise<PermissionState>
}

const CURRENT_GENERATION = '当前'
const AUTHOR_SECTION = '作者资料'
const ARCHIVE_SECTION = '上传归档'
const AUTHOR_INDEX_FILE_NAME = '作者片段索引.json'
const README_FILE_NAME = '目录说明.md'
const AUTHOR_INDEX_LIMIT_BYTES = 1024 * 1024

/** 未建索引时扫描目录：跳过历史旧代后缀文件，只取当前文件。 */
const LEGACY_MASTER_PATTERN = /（上(?:上)?次）\.txt$/u

const listeners = new Set<() => void>()
let root: MaintenanceDirectory | null = null
let loaded: Promise<void> | undefined
let rootRevision = 0

const database = () => openDatabase('qimeng-maintenance-folders', 1, db => db.createObjectStore('roots'))
const storageKey = () => location.origin

export function safeMaintenanceName(name: string): boolean {
  if (name.trim() === '' || name === '.' || name === '..') return false
  // 逐字符判定而非正则控制字符类：同一口径（拒绝路径分隔符/冒号/控制字符），
  // 也避免 lint 对控制字符正则的误报。
  for (const char of name) {
    if (char === '/' || char === '\\' || char === ':' || char.charCodeAt(0) <= 0x1f) return false
  }
  return true
}

function isNotFound(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'NotFoundError'
}

async function optionalDirectory(parent: FileSystemDirectoryHandle, name: string): Promise<FileSystemDirectoryHandle | null> {
  try { return await parent.getDirectoryHandle(name) }
  catch (error) {
    if (isNotFound(error)) return null
    throw error
  }
}

async function writeFile(directory: FileSystemDirectoryHandle, name: string, content: string): Promise<void> {
  if (!safeMaintenanceName(name)) throw new Error('维护文件名不安全')
  const file = await directory.getFileHandle(name, { create: true })
  const writer = await file.createWritable()
  try { await writer.write(content); await writer.close() }
  catch (error) {
    try { await writer.abort() }
    catch (abortError) { throw new AggregateError([error, abortError], '维护文件写入及撤回均失败') }
    throw error
  }
}

export function maintenanceFolderSupported(): boolean {
  return typeof window !== 'undefined' && 'showDirectoryPicker' in window
}

export const maintenanceFolderStore = {
  subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener) } },
  snapshot: () => root,
  async load() {
    loaded ??= (async () => {
      const revision = rootRevision
      const db = await database()
      try {
        const stored = (await runTx<MaintenanceDirectory | undefined>(db, 'roots', 'readonly', store => store.get(storageKey()))) ?? null
        if (revision === rootRevision) root = stored
      } finally { db.close() }
      listeners.forEach(listener => listener())
    })().catch(error => { loaded = undefined; throw error })
    return loaded
  },
}

export async function chooseMaintenanceFolder(): Promise<MaintenanceDirectory> {
  // Call the picker before any awaited IO, retaining the user's activation.
  const picker = (window as Window & {
    showDirectoryPicker?(options: { mode: 'readwrite'; id: string }): Promise<MaintenanceDirectory>
  }).showDirectoryPicker
  if (!picker) throw new Error('当前浏览器未提供目录读写，请使用文件导入或在支持目录授权的浏览器打开')
  const selected = await picker.call(window, { mode: 'readwrite', id: 'qimeng-maintenance' })
  if (await selected.requestPermission({ mode: 'readwrite' }) !== 'granted') throw new Error('维护目录未获得读写授权，请确认目录授权')
  const current = await selected.getDirectoryHandle(CURRENT_GENERATION, { create: true })
  await current.getDirectoryHandle(AUTHOR_SECTION, { create: true })
  await selected.getDirectoryHandle(ARCHIVE_SECTION, { create: true })
  await writeFile(selected, README_FILE_NAME, MAINTENANCE_README)
  const db = await database()
  try { await runTx(db, 'roots', 'readwrite', store => store.put(selected, storageKey())) }
  finally { db.close() }
  rootRevision++
  root = selected
  listeners.forEach(listener => listener())
  return selected
}

export async function authorizeMaintenanceFolder(): Promise<MaintenanceDirectory> {
  if (!root) throw new Error('请先选择维护根目录')
  const selected = root
  if (await selected.requestPermission({ mode: 'readwrite' }) !== 'granted') throw new Error('维护目录尚未获得读写授权')
  return selected
}

export async function readMaintenanceTxt(selected: MaintenanceDirectory): Promise<File[]> {
  const currentGen = await optionalDirectory(selected, CURRENT_GENERATION)
  const currentAuthors = currentGen ? await optionalDirectory(currentGen, AUTHOR_SECTION) : null
  if (currentAuthors) {
    const files = await readTxtFolder(currentAuthors)
    if (files.length > 0) return files
  }
  const legacy = await optionalDirectory(selected, AUTHOR_SECTION)
  if (legacy) return readTxtFolder(legacy)
  if (currentAuthors) return []
  throw new DOMException('未找到作者资料目录', 'NotFoundError')
}

async function readTxtFolder(folder: FileSystemDirectoryHandle): Promise<File[]> {
  let indexFile: File
  try { indexFile = await (await folder.getFileHandle(AUTHOR_INDEX_FILE_NAME)).getFile() }
  catch (error) {
    if (!isNotFound(error)) throw error
    return readUnindexedTxt(folder)
  }
  if (indexFile.size > AUTHOR_INDEX_LIMIT_BYTES) throw new Error('作者片段索引超过1MiB')
  const names: unknown = JSON.parse(await indexFile.text())
  if (!Array.isArray(names) || !names.every(name => typeof name === 'string' && safeMaintenanceName(name) && name.toLowerCase().endsWith('.txt'))) {
    throw new Error('作者片段索引格式不合法')
  }
  return Promise.all(names.map(async name => (await folder.getFileHandle(name as string)).getFile()))
}

/** 文件名自然序比较（数字自然序 + 大小写不敏感 + 原串确定 tie-break，对齐服务端 natsort）。 */
function compareNaturalFileName(left: string, right: string): number {
  const primary = left.localeCompare(right, undefined, { numeric: true, sensitivity: 'base' })
  if (primary !== 0) return primary
  return left < right ? -1 : left > right ? 1 : 0
}

async function readUnindexedTxt(folder: FileSystemDirectoryHandle): Promise<File[]> {
  const files: File[] = []
  // Iteration is exposed by Chromium but omitted from some TypeScript DOM versions.
  const iterable = folder as FileSystemDirectoryHandle & { values(): AsyncIterable<FileSystemHandle> }
  for await (const entry of iterable.values()) {
    if (entry.kind === 'file' && entry.name.toLowerCase().endsWith('.txt') && !LEGACY_MASTER_PATTERN.test(entry.name)) {
      files.push(await (entry as FileSystemFileHandle).getFile())
    }
  }
  return files.sort((left, right) => compareNaturalFileName(left.name, right.name))
}

const MAINTENANCE_README = `# 影库本地维护目录

这里用于作者 TXT 清单读取与上传原件归档。

## 文件夹一览

| 位置 | 用途 |
| --- | --- |
| 当前/作者资料 | 放置作者总表.txt 或作者片段清单，供 Web「作者 TXT 导入」读取 |
| 上传归档 | 按媒体库和目标目录保存上传原件副本（同名保护不覆盖） |

数据库定期热备与快照恢复由服务端统一维护（SQLite 快照与 \`qimeng-server restore-snapshot\` CLI）。
`
