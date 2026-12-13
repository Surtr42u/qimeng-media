import { describe, expect, it } from 'vitest'
import {
  describeHashBackfill,
  describePhashBackfill,
  describeSystem,
  sampleNetwork,
  type NetworkSamples,
} from './system-monitor'

describe('维护页资源与流量展示', () => {
  it('零值是有效读数，缺失数据不伪装成零负载', () => {
    expect(describeSystem()).toMatchObject({ cpu: null, memory: null, diskPercent: null, uptime: '—' })
    expect(describeSystem({ cpuPercent: 0, memUsedBytes: 0, memTotalBytes: 100, uptimeSeconds: 61 })).toMatchObject({ cpu: 0, memory: 0, uptime: '1:01' })
  })
  it('保留全部存储路径及原有合计，不把不可采集项伪造为容量', () => {
    const view = describeSystem({ disks: [{ mount: '/data', usedBytes: 50, totalBytes: 100 }, { mount: '/media', usedBytes: 25, totalBytes: 100 }, { mount: '/missing' }] })
    expect(view.diskPercent).toBe(37.5)
    expect(view.diskFree).toBe('125 B')
    expect(view.disks.map(d => d.mount)).toEqual(['/data', '/media', '/missing'])
    expect(view.disks[2].percent).toBeNull()
  })
  it('累计为零仍开始采样；延迟响应按真实时间差计算，并忽略重复帧', () => {
    const first = sampleNetwork({ baseline: null, points: [] }, { appRxBytes: 0, appTxBytes: 0 }, 1000)
    const next = sampleNetwork(first, { appRxBytes: 6000, appTxBytes: 0 }, 7000)
    expect(next.points).toEqual([{ at: 7000, rx: 1000, tx: 0 }])
    expect(sampleNetwork(next, { appRxBytes: 6000, appTxBytes: 0 }, 7000)).toBe(next)
  })
  it('全机网卡变化不能混入应用流量，旧服务端不回退到全机口径', () => {
    const initial = { baseline: null, points: [] }
    expect(sampleNetwork(initial, { netRxBytes: 99999, netTxBytes: 99999 }, 1000)).toBe(initial)
    const first = sampleNetwork(initial, { appRxBytes: 0, appTxBytes: 0, netRxBytes: 1000 }, 1000)
    const next = sampleNetwork(first, { appRxBytes: 0, appTxBytes: 400, netRxBytes: 99999 }, 3000)
    expect(next.points).toEqual([{ at: 3000, rx: 0, tx: 200 }])
  })
  it('重启或计数器回退重新取基线，历史点不跨进程串联', () => {
    let samples = sampleNetwork({ baseline: null, points: [] }, { appRxBytes: 100, appTxBytes: 100, uptimeSeconds: 10 }, 1000)
    samples = sampleNetwork(samples, { appRxBytes: 200, appTxBytes: 200, uptimeSeconds: 12 }, 3000)
    expect(sampleNetwork(samples, { appRxBytes: 10, appTxBytes: 20, uptimeSeconds: 1 }, 5000).points).toEqual([])
  })
  it('窗口最多 60 点，断流后的旧采样不冒充最近两分钟', () => {
    let samples: NetworkSamples = { baseline: null, points: [] }
    for (let i = 0; i < 100; i++) samples = sampleNetwork(samples, { appRxBytes: i * 100, appTxBytes: i * 100 }, i * 2000)
    expect(samples.points).toHaveLength(60)
    samples = sampleNetwork(samples, { appRxBytes: 20000, appTxBytes: 20000 }, 400000)
    expect(samples.points).toHaveLength(1)
  })
})

describe('SHA-256 后台补算进度展示', () => {
  it('未取得状态或旧服务端缺字段时不伪造进度', () => {
    expect(describeHashBackfill()).toMatchObject({ percent: null, percentLabel: '—', stateLabel: '等待状态', rateLabel: '—' })
    expect(describeHashBackfill({ cpuPercent: 10 })).toMatchObject({ percent: null, percentLabel: '—', stateLabel: '未提供', rateLabel: '—' })
  })

  it('补算中、等待让路、全算完与空库分别给出清晰中文口径', () => {
    expect(describeHashBackfill({
      hashBackfill: { totalAssets: 200, hashedAssets: 50, pendingAssets: 150, progressPercent: 25, running: true, rateMBps: 40 },
    })).toEqual({
      percent: 25,
      percentLabel: '25%',
      stateLabel: '补算中',
      caption: '已算 50 / 200 · 待算 150',
      rateLabel: '40 MB/s',
    })
    expect(describeHashBackfill({
      hashBackfill: { totalAssets: 200, hashedAssets: 50, pendingAssets: 150, progressPercent: 25.4, running: false, rateMBps: 0 },
    })).toMatchObject({
      percentLabel: '25.4%',
      stateLabel: '等待让路',
      rateLabel: '不限速',
    })
    expect(describeHashBackfill({
      hashBackfill: { totalAssets: 120, hashedAssets: 120, pendingAssets: 0, progressPercent: 100, running: false, rateMBps: 60 },
    })).toMatchObject({
      percent: 100,
      percentLabel: '100%',
      stateLabel: '已完成',
      caption: '全部 120 项已完成 SHA-256 指纹索引',
    })
    expect(describeHashBackfill({
      hashBackfill: { totalAssets: 0, hashedAssets: 0, pendingAssets: 0, progressPercent: 100, running: false, rateMBps: 40 },
    })).toMatchObject({
      percent: 100,
      stateLabel: '暂无资产',
    })
  })
})

describe('感知哈希（dHash/pHash）后台补算进度展示', () => {
  it('未取得状态或旧服务端缺字段时不伪造进度', () => {
    expect(describePhashBackfill()).toMatchObject({ percent: null, percentLabel: '—', stateLabel: '等待状态', algoLabel: '—' })
    expect(describePhashBackfill({ cpuPercent: 10 })).toMatchObject({ percent: null, percentLabel: '—', stateLabel: '未提供', algoLabel: '—' })
  })

  it('透传算法版本、缺缩略图计数与完成状态', () => {
    expect(describePhashBackfill({
      phashBackfill: {
        totalAssets: 300,
        hashedAssets: 150,
        pendingAssets: 150,
        missingThumbAssets: 4,
        progressPercent: 50,
        running: true,
        algoVersion: 'v1',
      },
    })).toMatchObject({
      percent: 50,
      percentLabel: '50%',
      stateLabel: '补算中',
      algoLabel: 'v1',
      caption: '已算 150 / 300 · 待算 150（含 4 项缺 1024px 缩略图）',
    })
  })
})
