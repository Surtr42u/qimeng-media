import { expect, test, type Page } from '@playwright/test'

/** 所有请求都在浏览器拦截；合成路径/日志不含真实媒体或环境。 */
async function openMaintenance(page: Page, options: { unavailable?: boolean; narrow?: boolean; logsUnavailable?: boolean } = {}) {
  let frames = 0
  await page.addInitScript(() => {
    localStorage.setItem('qimeng_token', 'synthetic-browser-session')
    localStorage.setItem('qimeng_theme', 'light')
  })
  if (options.narrow) await page.setViewportSize({ width: 390, height: 844 })
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/v1/system/status') {
      if (options.unavailable) return route.fulfill({ status: 503, json: { message: 'synthetic unavailable' } })
      frames++
      return route.fulfill({ json: {
        cpuPercent: 11, memUsedBytes: 14, memTotalBytes: 32, uptimeSeconds: 2517 + frames * 2,
        netRxBytes: frames * 1048576, netTxBytes: frames * 2097152, appRxBytes: 0, appTxBytes: frames * 2048, version: 'synthetic-preview', devMode: true,
        disks: [{ mount: '/synthetic/data', usedBytes: 64, totalBytes: 100 }, { mount: '/synthetic/media', usedBytes: 80, totalBytes: 100 }],
      } })
    }
    if (path === '/api/v1/client-logs') {
      if (options.logsUnavailable) return route.fulfill({ status: 503, json: { message: 'synthetic unavailable' } })
      return route.fulfill({ json: { items: Array.from({ length: 7 }, (_, i) => ({ ts: 1_700_000_000_000 + i, level: 'error', message: `synthetic log ${i}`, page: '/app/maintenance' })) } })
    }
    await route.fulfill({ json: [] })
  })
  await page.goto('/app/maintenance')
}

test('概览进入独立存储明细与完整异常页，不展开撑高资源卡', async ({ page }, testInfo) => {
  await openMaintenance(page)
  await expect(page.getByRole('heading', { name: '服务与维护', exact: true })).toBeVisible()
  await expect(page.getByText(/开发模式未关/)).toBeVisible()
  await expect(page.getByRole('region', { name: '接收 / 下行', exact: true }).locator('.monitor-value')).toContainText('0 B', { timeout: 10000 })
  await expect(page.locator('.monitor-storage details')).toHaveCount(0)
  await page.getByRole('link', { name: /查看存储明细/ }).click()
  await expect(page).toHaveURL(/\/app\/maintenance\/storage$/)
  await expect(page.getByRole('heading', { name: '存储明细', exact: true })).toBeVisible()
  await expect(page.getByText('/synthetic/data', { exact: true })).toBeVisible()
  await expect(page.getByText('/synthetic/media', { exact: true })).toBeVisible()
  await page.screenshot({ path: testInfo.outputPath('storage-details-page.png'), fullPage: true, animations: 'disabled' })
  await page.locator('.manage-page-head').getByRole('link', { name: '服务与维护', exact: true }).click()
  await expect(page.locator('.monitor-network-details')).toHaveCount(0)
  await expect(page.getByRole('link', { name: /本机同步/ })).toHaveCount(0)
  await page.getByRole('link', { name: /客户端异常/ }).click()
  await expect(page).toHaveURL(/\/app\/maintenance\/client-errors$/)
  await expect(page.locator('.log-table tbody tr')).toHaveCount(7)
  await expect(page.getByRole('heading', { name: '客户端异常', exact: true })).toBeInViewport()
  await expect(page.locator('.log-table tbody tr').first()).toBeInViewport()
  await expect(page.getByRole('button', { name: /查看全部|收起/ })).toHaveCount(0)
  await page.screenshot({ path: testInfo.outputPath('client-errors-page.png'), fullPage: true, animations: 'disabled' })
  await page.locator('.manage-page-head').getByRole('link', { name: '服务与维护', exact: true }).click()
  await page.getByRole('link', { name: /数据管理/ }).click()
  await expect(page).toHaveURL(/\/app\/maintenance\/files$/)
  await page.goBack()
  await page.getByRole('link', { name: /回收站/ }).click()
  await expect(page).toHaveURL(/\/app\/maintenance\/trash$/)
})

test('窄屏及监控失败不阻断维护入口，不把缺失数据显示为零', async ({ page }) => {
  await openMaintenance(page, { unavailable: true, narrow: true })
  await expect(page.getByRole('button', { name: '重试监控', exact: true })).toBeVisible({ timeout: 10000 })
  await expect(page.locator('.monitor-gauge strong')).toHaveText('—')
  await expect(page.getByRole('link', { name: /数据管理/ })).toBeVisible()
  const overflow = await page.locator('.monitor-grid').evaluate(el => el.scrollWidth > el.clientWidth)
  expect(overflow).toBe(false)
})

test('上传页保持纯上传工作台，不再挂载已退役的服务器目录自动导入入口', async ({ page }) => {
  await openMaintenance(page)
  await page.getByRole('link', { name: /上传文件/ }).click()
  await expect(page.getByRole('heading', { name: '上传文件', exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: '目录浏览', exact: true })).toHaveCount(0)
  await expect(page.locator('.server-import-panel')).toHaveCount(0)
})

test('刷新日志失败仍可查上次记录，重试恢复原列表', async ({ page }) => {
  const options = { logsUnavailable: false }
  await openMaintenance(page, options)
  await page.getByRole('link', { name: /客户端异常/ }).click()
  await expect(page.locator('.log-table tbody tr')).toHaveCount(7)
  options.logsUnavailable = true
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByText(/以下保留上次成功记录/)).toBeVisible({ timeout: 10000 })
  await expect(page.locator('.log-table tbody tr')).toHaveCount(7)
  options.logsUnavailable = false
  await page.getByRole('button', { name: '重试日志', exact: true }).click()
  await expect(page.getByText(/客户端异常记录读取失败/)).toBeHidden()
  await expect(page.locator('.log-table tbody tr')).toHaveCount(7)
})
