package recommend

import "math"

// 多特征统一亲和引擎常量（ADR-0060）：
//   - parentTagDiscount：当同一资产同时挂有某标签及其子/孙标签时，祖先标签权重折减系数，
//     防止服务端写时自动补齐祖先导致标签分数重复双计；
//   - affinityPriorM：拉普拉斯/贝叶斯先验平滑等效样本数，防单次偶看特征霸榜；
//   - affinityConfidenceK：维度置信度饱和半值，同行证据越充分置信度越接近 1；
//   - affinityScaleFloor：池内最大亲和度归一化分母下限，防冷态噪声放大。
const (
	parentTagDiscount   = 0.45
	affinityPriorM      = 3.0
	affinityConfidenceK = 2.0
	affinityScaleFloor  = 0.25

	dimWeightTag           = 1.00
	dimWeightCharacter     = 0.90
	dimWeightRegularAuthor = 0.95
	dimWeightSource        = 0.75
	dimWeightCosAuthor     = 1.00
	dimWeightCosWork       = 0.95
)

type featureStat struct {
	sumLove float64
	count   int
}

type weightedTagKey struct {
	key    string
	weight float64
}

// computeAffinityScores 为当前候选池内每条资产计算多特征统一亲和分（[0, 1]）。
// 全部统计严格限定于传入的 items 候选池本身：常规流与 COS 流天然物理隔离零交叉。
func computeAffinityScores(items []Item, signals []itemSignals) []float64 {
	n := len(items)
	out := make([]float64, n)
	if n == 0 {
		return out
	}

	totalLove := 0.0
	for i := range signals {
		totalLove += signals[i].itemLove
	}
	if totalLove <= 0 {
		return out
	}
	priorLove := totalLove / float64(n)

	// 1. 预处理每条资产的层级标签（按 scope 分池统计 N_scope 与 df）与其余 5 维去重特征。
	scopeDocs := map[string]int{tagScopeVideo: 0, tagScopeImage: 0}
	tagDF := make(map[string]int)
	itemTagDetails := make([][]TagDetail, n)

	tagStats := make(map[string]featureStat)
	charStats := make(map[string]featureStat)
	regAuthorStats := make(map[string]featureStat)
	sourceStats := make(map[string]featureStat)
	cosAuthorStats := make(map[string]featureStat)
	cosWorkStats := make(map[string]featureStat)

	itemChars := make([][]string, n)
	itemRegAuthors := make([][]string, n)
	itemCosAuthors := make([][]string, n)

	for i := range items {
		it := &items[i]
		love := signals[i].itemLove
		scopeDocs[scopeForMediaType(it.MediaType)]++

		tags := effectiveTagsForItem(it)
		itemTagDetails[i] = tags
		for _, td := range tags {
			key := scopedTagKey(td.Scope, td.TagID)
			tagDF[key]++
			st := tagStats[key]
			st.sumLove += love
			st.count++
			tagStats[key] = st
		}

		if len(it.Characters) > 0 {
			chars := uniqueNonEmpty(it.Characters)
			itemChars[i] = chars
			for _, ch := range chars {
				st := charStats[ch]
				st.sumLove += love
				st.count++
				charStats[ch] = st
			}
		}

		if len(it.Authors) > 0 {
			var regIDs, cosIDs []string
			seenReg := make(map[string]struct{}, len(it.Authors))
			seenCos := make(map[string]struct{}, len(it.Authors))
			for _, au := range it.Authors {
				if au.AuthorID == "" {
					continue
				}
				if au.AuthorType == authorTypeCos {
					if _, dup := seenCos[au.AuthorID]; dup {
						continue
					}
					seenCos[au.AuthorID] = struct{}{}
					cosIDs = append(cosIDs, au.AuthorID)
					st := cosAuthorStats[au.AuthorID]
					st.sumLove += love
					st.count++
					cosAuthorStats[au.AuthorID] = st
				} else {
					if _, dup := seenReg[au.AuthorID]; dup {
						continue
					}
					seenReg[au.AuthorID] = struct{}{}
					regIDs = append(regIDs, au.AuthorID)
					st := regAuthorStats[au.AuthorID]
					st.sumLove += love
					st.count++
					regAuthorStats[au.AuthorID] = st
				}
			}
			itemRegAuthors[i] = regIDs
			itemCosAuthors[i] = cosIDs
		}

		if it.Source != "" {
			st := sourceStats[it.Source]
			st.sumLove += love
			st.count++
			sourceStats[it.Source] = st
		}

		if it.CosWork != "" {
			st := cosWorkStats[it.CosWork]
			st.sumLove += love
			st.count++
			cosWorkStats[it.CosWork] = st
		}
	}

	// 2. 分池计算标签 IDF = log(1 + N_scope / (1 + df))。
	tagIDF := make(map[string]float64, len(tagDF))
	for key, df := range tagDF {
		scope := scopeFromKey(key)
		nScope := max(scopeDocs[scope], df)
		tagIDF[key] = math.Log(1.0 + float64(nScope)/float64(1+df))
	}

	// 3. 逐资产按实际有效特征置信度动态加权融合 6 维亲和分（留一法防自回声）。
	raw := make([]float64, n)
	maxRaw := 0.0
	for i := range items {
		it := &items[i]
		selfLove := signals[i].itemLove
		weightedSum := 0.0
		totalWeight := 0.0

		if len(itemTagDetails[i]) > 0 {
			wTags := weightedTagsForItem(itemTagDetails[i], tagIDF)
			if score, conf, ok := weightedDimensionAffinity(wTags, tagStats, selfLove, priorLove); ok {
				w := dimWeightTag * conf
				weightedSum += w * score
				totalWeight += w
			}
		}
		if len(itemChars[i]) > 0 {
			if score, conf, ok := uniformDimensionAffinity(itemChars[i], charStats, selfLove, priorLove); ok {
				w := dimWeightCharacter * conf
				weightedSum += w * score
				totalWeight += w
			}
		}
		if len(itemRegAuthors[i]) > 0 {
			if score, conf, ok := uniformDimensionAffinity(itemRegAuthors[i], regAuthorStats, selfLove, priorLove); ok {
				w := dimWeightRegularAuthor * conf
				weightedSum += w * score
				totalWeight += w
			}
		}
		if it.Source != "" {
			if score, conf, ok := singleFeatureAffinity(it.Source, sourceStats, selfLove, priorLove); ok {
				w := dimWeightSource * conf
				weightedSum += w * score
				totalWeight += w
			}
		}
		if len(itemCosAuthors[i]) > 0 {
			if score, conf, ok := uniformDimensionAffinity(itemCosAuthors[i], cosAuthorStats, selfLove, priorLove); ok {
				w := dimWeightCosAuthor * conf
				weightedSum += w * score
				totalWeight += w
			}
		}
		if it.CosWork != "" {
			if score, conf, ok := singleFeatureAffinity(it.CosWork, cosWorkStats, selfLove, priorLove); ok {
				w := dimWeightCosWork * conf
				weightedSum += w * score
				totalWeight += w
			}
		}

		val := priorLove
		if totalWeight > 0 {
			val = weightedSum / totalWeight
		}
		raw[i] = val
		if val > maxRaw {
			maxRaw = val
		}
	}

	// 4. 归一化到 [0, 1] 动态区间（保留下限防微弱信号被过度放大）。
	scale := math.Max(maxRaw, affinityScaleFloor)
	for i := range raw {
		v := raw[i] / scale
		if v > 1.0 {
			v = 1.0
		}
		out[i] = v
	}
	return out
}

// effectiveTagsForItem 抽取并去重单资产的层级标签；仅当 TagDetails 为空时回退 Item.Tags。
func effectiveTagsForItem(it *Item) []TagDetail {
	if len(it.TagDetails) > 0 {
		out := make([]TagDetail, 0, len(it.TagDetails))
		seen := make(map[string]struct{}, len(it.TagDetails))
		defaultScope := scopeForMediaType(it.MediaType)
		for _, td := range it.TagDetails {
			scope := td.Scope
			if scope == "" {
				scope = defaultScope
			}
			id := td.TagID
			if id == "" {
				id = td.Name
			}
			if id == "" {
				continue
			}
			key := scopedTagKey(scope, id)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, TagDetail{
				TagID:    id,
				Scope:    scope,
				Name:     td.Name,
				ParentID: td.ParentID,
			})
		}
		return out
	}
	if len(it.Tags) == 0 {
		return nil
	}
	scope := scopeForMediaType(it.MediaType)
	out := make([]TagDetail, 0, len(it.Tags))
	seen := make(map[string]struct{}, len(it.Tags))
	for _, name := range it.Tags {
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, TagDetail{
			TagID: name,
			Scope: scope,
			Name:  name,
		})
	}
	return out
}

// weightedTagsForItem 计算单资产内各标签的 IDF × 层级折减权重：
// 若资产同时挂载父标签与其子/孙标签，则祖先标签乘以 parentTagDiscount (0.45)。
func weightedTagsForItem(tags []TagDetail, tagIDF map[string]float64) []weightedTagKey {
	hasChild := make(map[string]struct{}, len(tags))
	for _, td := range tags {
		if td.ParentID != "" {
			hasChild[scopedTagKey(td.Scope, td.ParentID)] = struct{}{}
		}
	}
	out := make([]weightedTagKey, 0, len(tags))
	for _, td := range tags {
		key := scopedTagKey(td.Scope, td.TagID)
		w := tagIDF[key]
		if _, isAncestor := hasChild[key]; isAncestor {
			w *= parentTagDiscount
		}
		if w > 0 {
			out = append(out, weightedTagKey{key: key, weight: w})
		}
	}
	return out
}

func weightedDimensionAffinity(keys []weightedTagKey, stats map[string]featureStat, selfLove, priorLove float64) (float64, float64, bool) {
	num := 0.0
	den := 0.0
	peerObs := 0
	for _, wk := range keys {
		st := stats[wk.key]
		otherCount := st.count - 1
		if otherCount <= 0 {
			continue
		}
		otherSum := math.Max(0, st.sumLove-selfLove)
		smoothed := (otherSum + affinityPriorM*priorLove) / (float64(otherCount) + affinityPriorM)
		num += wk.weight * smoothed
		den += wk.weight
		peerObs += otherCount
	}
	if den <= 0 || peerObs <= 0 {
		return 0, 0, false
	}
	conf := float64(peerObs) / (float64(peerObs) + affinityConfidenceK)
	return num / den, conf, true
}

func uniformDimensionAffinity(keys []string, stats map[string]featureStat, selfLove, priorLove float64) (float64, float64, bool) {
	sum := 0.0
	used := 0
	peerObs := 0
	for _, key := range keys {
		st := stats[key]
		otherCount := st.count - 1
		if otherCount <= 0 {
			continue
		}
		otherSum := math.Max(0, st.sumLove-selfLove)
		sum += (otherSum + affinityPriorM*priorLove) / (float64(otherCount) + affinityPriorM)
		used++
		peerObs += otherCount
	}
	if used == 0 || peerObs <= 0 {
		return 0, 0, false
	}
	conf := float64(peerObs) / (float64(peerObs) + affinityConfidenceK)
	return sum / float64(used), conf, true
}

func singleFeatureAffinity(key string, stats map[string]featureStat, selfLove, priorLove float64) (float64, float64, bool) {
	st := stats[key]
	otherCount := st.count - 1
	if otherCount <= 0 {
		return 0, 0, false
	}
	otherSum := math.Max(0, st.sumLove-selfLove)
	smoothed := (otherSum + affinityPriorM*priorLove) / (float64(otherCount) + affinityPriorM)
	conf := float64(otherCount) / (float64(otherCount) + affinityConfidenceK)
	return smoothed, conf, true
}

func scopedTagKey(scope, tagID string) string {
	return scope + "\x00" + tagID
}

func scopeFromKey(key string) string {
	for i := 0; i < len(key); i++ {
		if key[i] == '\x00' {
			return key[:i]
		}
	}
	return tagScopeImage
}

func uniqueNonEmpty(vals []string) []string {
	out := make([]string, 0, len(vals))
	seen := make(map[string]struct{}, len(vals))
	for _, v := range vals {
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
