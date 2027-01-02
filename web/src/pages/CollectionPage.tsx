import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { MediaCard } from '@/components/media/MediaCard'
import { InfiniteTail } from '@/components/media/InfiniteTail'
import { Pill } from '@/components/ui/pill'
import { SkeletonGrid } from '@/components/ui/skeleton-grid'
import { useAutoMore } from '@/hooks/use-auto-more'
import {
  useAssetsInfinite,
  useAssetFacets,
  assetToCard,
  type AssetListParams,
  type MediaType,
} from '@/hooks/use-assets'
import { useAuthors } from '@/hooks/use-authors'
import { CreatorNewWorks } from '@/components/author/CreatorNewWorks'
import { CreatorProfileCard } from '@/components/author/CreatorProfileCard'
import { useTags } from '@/hooks/use-tags'
import { DEFAULT_PAGE_SIZE, LOCALE_ZH } from '@/lib/constants'
import { formatFacetOptions } from '@/lib/four-dim-filters'
import { assetDetail, assetDetailNavState, buildAssetNavContext } from '@/lib/route-keys'
import { tagScopeLabel } from '@/lib/tag-tree'
import {
  parseCollectionFilterParams,
  writeCollectionFilterParams,
  type CollectionFilterState,
} from './collection-state'

/**
 * 集合子页（/app/collection/tag/:name 与 /app/collection/author/:name）：
 * 数据页/完整榜单页点标签行或作者行进入——旧项目语义「点标签看该标签所有文件、
 * 点作者看该作者所有文件」，展示复用相册页同款媒体卡网格（用户拍板）。
 * 阶段 B 已接真实数据：tag 按 name 查 /tags 拿 id（tagMode=exact），author 按
 * displayName 查 /authors 拿 id（authorId 精确过滤）；找不到实体显示空态。
 * 注意 useParams 自带 URL 解码（中文名无需处理）；多标签同名不存在时不猜 id。
 *
 * 作者页筛选胶囊栏（2026-09-05 反馈④，旧版作者文件页芯片栏对齐，GUIDE_UI）：
 * 常规作者=「角色/类型」两组、COS 作者=「作品/类型」两组（旧版 COS 的角色即
 * 按作品名分组，统一用「作品」语义呈现；旧版常规作者的「作品」=出处概念，
 * web 协议无对应数据，不做）。胶囊计数经 GET /assets/facets（authorId 恒传，
 * 每维独立请求排自身口径——被渲染维自身参数省略，见 hooks/use-assets.ts
 * useAssetFacets，B-3 已合并原专用 use-collection-facets.ts）；
 * 选中状态拼进 useAssetsInfinite 参数（work/character/mediaType，协议单值参数，
 * 故每维单选：点已选胶囊取消、点同行另一胶囊切换）。交互对齐旧版：点值胶囊
 * 只更新选中不收起（多选不退出）、点「收起 ▲」折叠且区域完全隐藏、点维度胶囊
 * 再展开。初始默认收起（2026-09-17 用户拍板，对齐相册/搜索页口径）。
 */

/** 「 ·COS」后缀 = format.ts authorDisplayName 给 COS 作者追加的展示标识。
 *  剥后缀工具就近放本模块而非 format.ts：format.ts 是多页共享纯函数模块
 *  （本任务禁改），且该后缀仅服务集合页的 displayName 反查，内聚此处。 */
const COS_DISPLAY_SUFFIX = ' ·COS'
function stripCosSuffix(name: string): string {
  return name.endsWith(COS_DISPLAY_SUFFIX) ? name.slice(0, -COS_DISPLAY_SUFFIX.length) : name
}

export default function CollectionPage() {
  const navigate = useNavigate()
  const { kind = 'tag', name = '' } = useParams()
  const [searchParams, setSearchParams] = useSearchParams()
  const showNewWorks = searchParams.get('section') === 'updates'
  const requestedAuthorId = searchParams.get('authorId')
  const requestedTagId = searchParams.get('tagId')
  const isAuthor = kind === 'author'
  const kindLabel = isAuthor ? '作者' : '标签'

  const { data: tags, isLoading: tagsLoading } = useTags({ includeHidden: true, enabled: !isAuthor })
  const { data: authors, isLoading: authorsLoading } = useAuthors(isAuthor)

  // 按 tagId（跨池同名精确消歧）或名称反查标签；按 authorId 或显示名反查作者
  const tag = isAuthor
    ? undefined
    : requestedTagId
      ? tags?.find((t) => t.id === requestedTagId)
      : tags?.find((t) => t.name === name)
  const authorMatches = authors?.filter(a => a.displayName === name || a.displayName === stripCosSuffix(name)) ?? []
  const author = isAuthor
    ? requestedAuthorId ? authors?.find(a => a.id === requestedAuthorId)
      : authorMatches.length === 1 ? authorMatches[0] : undefined
    : undefined
  const found = isAuthor ? author : tag

  // ---------- 作者页筛选胶囊状态 ----------
  // 协议 work/character/mediaType 为单值参数（openapi），每维单选；
  // 常规作者只涉 character、COS 作者只涉 work，另一维状态闲置。
  // 筛选值双向同步至 URL query（保留 authorId/section，replace 不污染返回栈），
  // 从详情页返回集合页时按 URL 自动还原，切换作者/标签路径天然不继承旧参数。
  const isCosAuthor = author?.type === 'cos'
  const attrLabel = isCosAuthor ? '作品' : '角色'
  const { attrSel, mediaType } = useMemo(
    () => parseCollectionFilterParams(searchParams, isCosAuthor),
    [searchParams, isCosAuthor],
  )
  const [dim, setDim] = useState<'attr' | 'type'>('attr')
  // 默认收起（2026-09-17 用户拍板，对齐相册/搜索页「默认收起+按钮点亮」口径）；
  // 点维度胶囊/切维度仍按旧版交互展开
  const [expanded, setExpanded] = useState(false)

  // 路由复用组件实例（/app/collection/:kind/:name 只换参数）：作者/标签切换时重置
  // 本地抽屉UI状态（不依赖 async authorId 加载跳变，防止详情返回还原期误清空）。
  const authorId = author?.id
  const targetKey = `${kind}\0${name}\0${requestedAuthorId ?? ''}`
  const [prevTargetKey, setPrevTargetKey] = useState(targetKey)
  if (prevTargetKey !== targetKey) {
    setPrevTargetKey(targetKey)
    setDim('attr')
    setExpanded(false) // 重置=回默认态，默认收起（同上）
  }

  const updateFilters = useCallback(
    (updater: (current: CollectionFilterState) => CollectionFilterState) => {
      setSearchParams(
        (prev) =>
          writeCollectionFilterParams(
            prev,
            updater(parseCollectionFilterParams(prev, isCosAuthor)),
            isCosAuthor,
          ),
        { replace: true },
      )
    },
    [setSearchParams, isCosAuthor],
  )

  const attrQueryParams = useMemo(
    () =>
      !attrSel
        ? {}
        : isCosAuthor
          ? { work: attrSel.value }
          : {
              character: attrSel.value,
              ...(attrSel.sourceName ? { source: attrSel.sourceName } : {}),
            },
    [attrSel, isCosAuthor],
  )

  // 胶囊计数（排自身口径）：作品/角色维请求缺自身参数（带类型选择），类型维
  // 请求缺 mediaType（带作品/角色选择）；authorId 恒传锁定该作者范围
  const facetsEnabled = !!authorId && !showNewWorks
  const attrFacets = useAssetFacets(
    { authorId, ...(mediaType ? { mediaType } : {}) },
    facetsEnabled,
  )
  const typeFacets = useAssetFacets(
    { authorId, ...attrQueryParams },
    facetsEnabled,
  )

  // 作品/角色维候选：facets 角色行=常规角色（kind=character）∪ COS 作品
  // （kind=work）按分区合并，按作者 type 取对应 kind；常规角色应用 D-12 同名跨出处消歧
  const attrOptions = useMemo(
    () =>
      formatFacetOptions(
        (attrFacets.data?.characters ?? []).filter((b) => b.kind === (isCosAuthor ? 'work' : 'character')),
      ),
    [attrFacets.data, isCosAuthor],
  )
  // 类型维候选：facets 固定 all/image/animated_image/video 四项，剔除「全部」
  // 桶——「全部」=清除类型选择的独立胶囊，不计数（旧版「数量不含全部/收起」）
  const typeOptions = useMemo(
    () => (typeFacets.data?.types ?? []).filter((b) => b.key !== 'all'),
    [typeFacets.data],
  )

  const listParams = useMemo<AssetListParams>(() => {
    // includeCos：集合页语义=该标签/作者名下全部文件，不受默认 COS 排除影响
    //（COS 作者（type=cos，如蠢沫沫）的文件如不显式包含，列表恒空）
    if (isAuthor) {
      if (!author?.id) return {}
      return {
        authorId: author.id,
        includeCos: true,
        limit: DEFAULT_PAGE_SIZE,
        // 筛选胶囊选中状态拼进列表参数（work/character 按作者 type 二选一，消歧角色联动 source）
        ...attrQueryParams,
        ...(mediaType ? { mediaType } : {}),
      }
    }
    // exact：该标签的全部文件（与搜索页的模糊命中区分——集合页是精确归属）
    return tag?.id
      ? { tagIds: [tag.id], tagMode: 'exact', includeCos: true, limit: DEFAULT_PAGE_SIZE }
      : {}
  }, [isAuthor, author, tag, attrQueryParams, mediaType])

  const {
    data: pages, isFetchingNextPage, isPlaceholderData, fetchNextPage, hasNextPage, isError,
  } = useAssetsInfinite(listParams, !!found)
  const items = useMemo(() => pages?.pages.flatMap((pg) => pg.items ?? []) ?? [], [pages])
  // 稳定打开回调 + 批次导航上下文（不含 backdrop：集合页带路径参数，靠 URL 驱动返回保态）
  const collectionNav = useMemo(() => buildAssetNavContext(items), [items])
  const collectionNavRef = useRef(collectionNav)
  useEffect(() => {
    collectionNavRef.current = collectionNav
  }, [collectionNav])
  const openCard = useCallback(
    (id?: string) => {
      if (!id) return
      const state = assetDetailNavState(collectionNavRef.current, id)
      navigate(assetDetail(id), state ? { state } : undefined)
    },
    [navigate],
  )

  // E3 无感加载哨兵：enabled 与原 pill 的 when 同口径（实体未定位不挂不拉）。
  // 完成后重装观察器，防快速滚动中哨兵滞留提前区导致停拉；错误期停拉避免死循环。
  const sentinelRef = useAutoMore(
    !!found && hasNextPage && !isError && !isFetchingNextPage && !isPlaceholderData,
    () => {
      if (!isFetchingNextPage && !isPlaceholderData) void fetchNextPage()
    },
  )

  // 标题计数：**当前筛选下的列表总数**优先（首响 totalMatched，与尾部「共 N 项」
  // 同口径，App 端 AuthorCollectionScreen 同款）——实体 fileCount 是实体全量、
  // 不含胶囊/类型收窄，先取会在筛选后多报且与尾部自相矛盾（2026-10-10 审计）；
  // 列表未回来时仍由 fileCount 兜底。无筛选时两者同值（列表恒 includeCos=true）。
  const count = pages?.pages[0]?.totalMatched ?? (isAuthor ? author?.fileCount : tag?.fileCount) ?? 0

  // 加载中文案（实体列表仍在拉取）
  const loading = (isAuthor ? authorsLoading : tagsLoading)

  // 维度胶囊点击：点非当前维度=切换并展开（旧版「切模式默认展开」）；
  // 点当前维度=切换展开/折叠（旧版「点已选芯片切换展开/折叠状态」）
  const dimClick = (d: 'attr' | 'type') => {
    if (dim === d) setExpanded((v) => !v)
    else {
      setDim(d)
      setExpanded(true)
    }
  }

  return (
    <div className="page" id="page-collection">
      <div className="page-head">
        <h2>{isAuthor ? '作者主页' : name}</h2>
        <p>
          {!isAuthor && tag?.scope ? `${tagScopeLabel(tag.scope)}标签` : kindLabel} · {count} 个文件
        </p>
      </div>
      {isAuthor && author?.id && <CreatorProfileCard key={author.id} author={{ ...author, id: author.id }} />}
      {isAuthor && !requestedAuthorId && authorMatches.length > 1 && <p role="alert">存在同名作者，请从作者管理中选择明确的作者身份。</p>}
      {isAuthor && author?.id && <div className="creator-content-tabs" role="group" aria-label="作者内容分区">
        <Pill active={!showNewWorks} onClick={() => { const next = new URLSearchParams(searchParams); next.delete('section'); setSearchParams(next, { replace: true }) }}>本地作品</Pill>
        <Pill active={showNewWorks} onClick={() => { const next = new URLSearchParams(searchParams); next.set('section', 'updates'); setSearchParams(next, { replace: true }) }}>作者新作</Pill>
      </div>}
      {isAuthor && author?.id && showNewWorks ? <CreatorNewWorks key={author.id} authorId={author.id} /> : <>
      {isAuthor && author ? (
        <section className="filter-card" aria-label="文件筛选">
          {/* 维度行：徽标=各维候选数（不含「全部/收起」——旧版芯片文字口径） */}
          <div className="pill-row" role="group">
            <span className="pill-row-item">
              <Pill active={dim === 'attr'} onClick={() => dimClick('attr')}>
                {attrLabel} <span className="pill-count">{attrOptions.length}</span>
              </Pill>
            </span>
            <span className="pill-row-item">
              <span className="pill-divider" aria-hidden="true" />
              <Pill active={dim === 'type'} onClick={() => dimClick('type')}>
                类型 <span className="pill-count">{typeOptions.length}</span>
              </Pill>
            </span>
          </div>
          {/* 值行：只展示当前维度胶囊；「收起 ▲」折叠后区域完全隐藏（旧版口径），
              再展开靠点维度胶囊；点值胶囊只更新选中不收起（多选不退出） */}
          {expanded ? (
            <>
              <div className="pill-row value-row expanded">
                {dim === 'attr'
                  ? attrOptions.map((o) => {
                      const pickSource = o.disambiguated ? o.sourceName : undefined
                      const isActive =
                        attrSel !== null &&
                        attrSel.value === o.value &&
                        (attrSel.sourceName !== undefined ? attrSel.sourceName === o.sourceName : !o.disambiguated)
                      return (
                        <Pill
                          key={`${o.value}:${o.sourceName ?? ''}`}
                          active={isActive}
                          onClick={() =>
                            updateFilters((current) => ({
                              ...current,
                              attrSel:
                                current.attrSel !== null &&
                                current.attrSel.value === o.value &&
                                current.attrSel.sourceName === pickSource
                                  ? null
                                  : {
                                      value: o.value,
                                      ...(pickSource ? { sourceName: pickSource } : {}),
                                    },
                            }))
                          }
                        >
                          {o.label}
                          {o.count !== undefined ? (
                            <span className="pill-count">{o.count.toLocaleString(LOCALE_ZH)}</span>
                          ) : null}
                        </Pill>
                      )
                    })
                  : (
                    <>
                      <Pill
                        active={mediaType === null}
                        onClick={() => updateFilters((current) => ({ ...current, mediaType: null }))}
                      >
                        全部
                      </Pill>
                      {typeOptions.map((o) => (
                        <Pill
                          key={o.key}
                          active={mediaType === o.key}
                          onClick={() =>
                            updateFilters((current) => ({
                              ...current,
                              mediaType: current.mediaType === o.key ? null : (o.key as MediaType),
                            }))
                          }
                        >
                          {o.name}
                          <span className="pill-count">{o.fileCount.toLocaleString(LOCALE_ZH)}</span>
                        </Pill>
                      ))}
                    </>
                  )}
              </div>
              <div className="expand-row">
                <button className="expand-btn" type="button" onClick={() => setExpanded(false)}>
                  收起 ▲
                </button>
              </div>
            </>
          ) : null}
        </section>
      ) : null}
      {loading ? (
        <SkeletonGrid className="media-grid" count={12} />
      ) : items.length ? (
        <div className="media-grid">
          {items.map((a) => (
            <MediaCard key={a.id} {...assetToCard(a)} onOpen={openCard} />
          ))}
        </div>
      ) : (
        <p className="grid-empty">
          {isAuthor && (attrSel || mediaType)
            ? '该筛选组合下暂无内容，换个胶囊试试。'
            : `该${kindLabel}下暂无内容。`}
        </p>
      )}
      {/* E3 无感加载尾部（三件套见 components/media/InfiniteTail）；哨兵
          仅在集合存在（found）时挂载 */}
      <InfiniteTail
        isFetchingNextPage={isFetchingNextPage}
        hasNextPage={hasNextPage}
        itemCount={items.length}
        sentinelRef={sentinelRef}
        sentinelActive={!!found}
      />
      </>}
    </div>
  )
}
