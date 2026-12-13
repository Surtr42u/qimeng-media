// Package perceptualhash 提供纯 Go 实现的缩略图感知哈希（dHash64 / pHash64）与视觉相似聚类算法（Phase 6 D-13）。
//
// 设计边界：
//   - 仅解码 Phase 2 产出的 1024px 缩略图（WebP/JPEG/PNG，先 DecodeConfig 校像素上限防 OOM），
//     绝不调用 ffmpeg、绝不重解码媒体原件、绝不执行自动删除。
//   - 算法公式与位序由 AlgoVersion("v1") 与单元测试黄金向量锁定：
//   - dHash64：可分离面积/双线性下采样至 9×8 Rec.601 灰度，按行主序比较 lum(x,y) > lum(x+1,y) 生成 MSB 优先 64 位。
//   - pHash64：下采样至 32×32 Rec.601 灰度，计算二维正交 DCT-II 左上 8×8 系数，
//     直流项 [0][0] 固定置 0（最高位 bit 63），其余 63 个交流系数与中位数比较生成 63 位。
//   - 聚类采用鸽笼多索引分桶（Multi-Index Hashing）保证与暴力枚举 100% 一致的精确召回，
//     结合确定性锚点星型聚类杜绝链式漂移与 O(N^2) 边表内存爆炸。
package perceptualhash
