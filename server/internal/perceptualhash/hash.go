package perceptualhash

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg" // 注册 JPEG 解码器供 DecodeThumbnail 使用
	_ "image/png"  // 注册 PNG 解码器供 DecodeThumbnail 使用
	"io"
	"math"
	"math/bits"
	"slices"

	_ "golang.org/x/image/webp" // 注册纯 Go WebP 解码器（无 CGo），支持 Phase 2 1024px WebP 缩略图
)

const (
	// AlgoVersion 标识当前 dHash64/pHash64 算法与下采样契约版本；
	// 任何改变位输出的算法调整都必须递增此版本并触发后台重算。
	AlgoVersion = "v1"

	// MaxDecodeWidth / MaxDecodeHeight / MaxDecodePixels 限制缩略图解码前的像素上限，
	// 防止损坏或畸形缩略图触发大内存分配（OOM）。
	MaxDecodeWidth  = 4096
	MaxDecodeHeight = 4096
	MaxDecodePixels = MaxDecodeWidth * MaxDecodeHeight

	// MaxThumbnailFileBytes 限制单张缩略图读取字节上限（单位：字节，32 MiB）。
	MaxThumbnailFileBytes = 32 << 20

	dhashWidth   = 9
	dhashHeight  = 8
	phashSize    = 32
	phashLowFreq = 8
	phashACCount = phashLowFreq*phashLowFreq - 1

	// Rec.601 标准亮度系数（BT.601 固定常量，作用于预乘归一后的 [0, 255] RGB 通道）。
	lumaWeightR = 0.299
	lumaWeightG = 0.587
	lumaWeightB = 0.114

	// dctZeroEpsilon 抑制纯色/零梯度图像在 IEEE-754 浮点余弦求和下的 ~1e-13 残留噪声，
	// 保证纯色图在不同 CPU/FMA 架构下稳定输出全 0 的 pHash64。
	dctZeroEpsilon = 1e-9

	// dhashZeroEpsilon 抑制纯色/零梯度图像在面积平均重采样下的 ~1e-14 浮点残留噪声，
	// 与 dctZeroEpsilon 同构，保证纯色图在不同 CPU/FMA 架构下稳定输出全 0 的 dHash64。
	dhashZeroEpsilon = 1e-9
)

var (
	// ErrThumbnailTooLarge 表示缩略图文件字节数超出 MaxThumbnailFileBytes 上限。
	ErrThumbnailTooLarge = errors.New("perceptualhash: 缩略图体积超过上限")
	// ErrUnsupportedFormat 表示缩略图格式不在 WebP/JPEG/PNG 白名单内。
	ErrUnsupportedFormat = errors.New("perceptualhash: 不支持的缩略图格式")
	// ErrImageDimensionsExceeded 表示缩略图声明尺寸非法或超过 4096×4096 安全上限。
	ErrImageDimensionsExceeded = errors.New("perceptualhash: 缩略图尺寸超出安全上限")
)

var (
	dctCosTable [phashLowFreq][phashSize]float64
	dctAlpha    [phashLowFreq]float64
)

func init() {
	dctAlpha[0] = math.Sqrt(1.0 / float64(phashSize))
	for u := 1; u < phashLowFreq; u++ {
		dctAlpha[u] = math.Sqrt(2.0 / float64(phashSize))
	}
	for u := 0; u < phashLowFreq; u++ {
		for x := 0; x < phashSize; x++ {
			dctCosTable[u][x] = math.Cos(float64(2*x+1) * float64(u) * math.Pi / float64(2*phashSize))
		}
	}
}

// DecodeThumbnail 以纯 Go 安全解码 WebP/JPEG/PNG 缩略图流：
// 先限制字节数并通过 image.DecodeConfig 校验格式与像素上限（≤4096×4096），通过后才分配像素缓冲解码。
func DecodeThumbnail(r io.Reader) (image.Image, error) {
	if r == nil {
		return nil, errors.New("perceptualhash: 输入流为空")
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxThumbnailFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("perceptualhash: 读取缩略图流: %w", err)
	}
	if len(data) > MaxThumbnailFileBytes {
		return nil, ErrThumbnailTooLarge
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("perceptualhash: 解析缩略图头失败: %w", err)
	}
	switch format {
	case "webp", "jpeg", "png":
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedFormat, format)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > MaxDecodeWidth || cfg.Height > MaxDecodeHeight ||
		int64(cfg.Width)*int64(cfg.Height) > MaxDecodePixels {
		return nil, fmt.Errorf("%w: %dx%d", ErrImageDimensionsExceeded, cfg.Width, cfg.Height)
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("perceptualhash: 解码缩略图失败: %w", err)
	}
	return img, nil
}

// Compute 计算给定图像的 64 位 dHash 与 64 位 pHash。
// 透明像素按 Go 标准预乘 RGBA 语义自然衰减至黑色，保证跨格式确定性；空图像返回 (0, 0)。
func Compute(img image.Image) (dhash64, phash64 uint64) {
	if img == nil {
		return 0, 0
	}
	bounds := img.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return 0, 0
	}
	gray9x8, gray32x32 := downsampleGrayDual(img)
	return computeDHash(gray9x8), computePHash(gray32x32)
}

// HammingDistance 返回两个 64 位感知哈希之间的汉明距离（范围 0..64）。
func HammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

// Uint64ToInt64 将 64 位无符号哈希按原位模式转为有符号 int64 以便写入 SQLite INTEGER。
func Uint64ToInt64(v uint64) int64 { return int64(v) }

// Int64ToUint64 将 SQLite INTEGER 读出的有符号 int64 还原为无符号 64 位哈希。
func Int64ToUint64(v int64) uint64 { return uint64(v) }

// computeDHash 对 9×8 灰度网格按行主序计算水平梯度哈希（MSB 优先：y=0,x=0 在 bit 63）。
func computeDHash(gray []float64) uint64 {
	var hash uint64
	for y := 0; y < dhashHeight; y++ {
		row := y * dhashWidth
		for x := 0; x < dhashWidth-1; x++ {
			hash <<= 1
			if gray[row+x]-gray[row+x+1] > dhashZeroEpsilon {
				hash |= 1
			}
		}
	}
	return hash
}

// computePHash 对 32×32 灰度网格执行可分离二维正交 DCT-II，取左上 8×8 低频系数；
// 直流分量 [0][0] 固定置 0（bit 63），其余 63 个交流分量与精确中位数（排序下标 31）比较生成 bit 62..0。
func computePHash(gray []float64) uint64 {
	var tmp [phashSize][phashLowFreq]float64
	for y := 0; y < phashSize; y++ {
		row := y * phashSize
		for u := 0; u < phashLowFreq; u++ {
			sum := 0.0
			for x := 0; x < phashSize; x++ {
				sum += gray[row+x] * dctCosTable[u][x]
			}
			tmp[y][u] = dctAlpha[u] * sum
		}
	}

	var (
		dct [phashLowFreq][phashLowFreq]float64
		ac  [phashACCount]float64
	)
	acIdx := 0
	for v := 0; v < phashLowFreq; v++ {
		for u := 0; u < phashLowFreq; u++ {
			sum := 0.0
			for y := 0; y < phashSize; y++ {
				sum += tmp[y][u] * dctCosTable[v][y]
			}
			val := dctAlpha[v] * sum
			if math.Abs(val) < dctZeroEpsilon {
				val = 0
			}
			dct[v][u] = val
			if v != 0 || u != 0 {
				ac[acIdx] = val
				acIdx++
			}
		}
	}

	sortedAC := ac
	slices.Sort(sortedAC[:])
	median := sortedAC[phashACCount/2]

	var hash uint64
	for v := 0; v < phashLowFreq; v++ {
		for u := 0; u < phashLowFreq; u++ {
			hash <<= 1
			if (v != 0 || u != 0) && dct[v][u] > median {
				hash |= 1
			}
		}
	}
	return hash
}

// downsampleGrayDual 单遍扫描原图亮度行并同时输出 9×8（dHash）与 32×32（pHash）
// 灰度网格：与分别调用两次单尺度重采样逐位等价，消除第二遍逐像素亮度提取。
func downsampleGrayDual(img image.Image) (gray9x8, gray32x32 []float64) {
	bounds := img.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()

	// 阶段 1：逐行提取一次 Rec.601 亮度，同时水平重采样至 dhashWidth 与 phashSize。
	rowBuf := make([]float64, srcW)
	horiz9 := make([]float64, srcH*dhashWidth)
	horiz32 := make([]float64, srcH*phashSize)
	for sy := 0; sy < srcH; sy++ {
		extractLumaRow(img, bounds.Min.Y+sy, bounds.Min.X, srcW, rowBuf)
		resample1D(rowBuf, horiz9[sy*dhashWidth:(sy+1)*dhashWidth])
		resample1D(rowBuf, horiz32[sy*phashSize:(sy+1)*phashSize])
	}

	// 阶段 2：各自逐列垂直重采样。
	colSrc := make([]float64, srcH)
	gray9x8 = resampleVertical(horiz9, srcH, dhashWidth, dhashHeight, colSrc)
	gray32x32 = resampleVertical(horiz32, srcH, phashSize, phashSize, colSrc)
	return gray9x8, gray32x32
}

func resampleVertical(horiz []float64, srcH, dstW, dstH int, colSrc []float64) []float64 {
	colDst := make([]float64, dstH)
	out := make([]float64, dstW*dstH)
	for dx := 0; dx < dstW; dx++ {
		for sy := 0; sy < srcH; sy++ {
			colSrc[sy] = horiz[sy*dstW+dx]
		}
		resample1D(colSrc, colDst)
		for dy := 0; dy < dstH; dy++ {
			out[dy*dstW+dx] = colDst[dy]
		}
	}
	return out
}

func extractLumaRow(img image.Image, y, minX, width int, dst []float64) {
	switch src := img.(type) {
	case *image.Gray:
		off := src.PixOffset(minX, y)
		for i := 0; i < width; i++ {
			dst[i] = float64(src.Pix[off+i])
		}
	case *image.RGBA:
		off := src.PixOffset(minX, y)
		for i := 0; i < width; i++ {
			p := off + i*4
			dst[i] = lumaWeightR*float64(src.Pix[p]) +
				lumaWeightG*float64(src.Pix[p+1]) +
				lumaWeightB*float64(src.Pix[p+2])
		}
	case *image.NRGBA:
		off := src.PixOffset(minX, y)
		for i := 0; i < width; i++ {
			p := off + i*4
			a := float64(src.Pix[p+3]) / 255.0
			dst[i] = (lumaWeightR*float64(src.Pix[p]) +
				lumaWeightG*float64(src.Pix[p+1]) +
				lumaWeightB*float64(src.Pix[p+2])) * a
		}
	case *image.YCbCr:
		// 1024px WebP（有损 VP8）与 JPEG 缩略图解码后均为 *image.YCbCr；值类型直调
		// color.YCbCr.RGBA() 避免每像素 img.At() 接口装箱，同时保留完整 16-bit 精度
		// 与通用路径 100% 逐位一致（严禁改用 8-bit YCbCrToRGB 防止 AlgoVersion="v1" 漂移）。
		yOff := src.YOffset(minX, y)
		for i := 0; i < width; i++ {
			ci := src.COffset(minX+i, y)
			r, g, b, _ := color.YCbCr{Y: src.Y[yOff+i], Cb: src.Cb[ci], Cr: src.Cr[ci]}.RGBA()
			dst[i] = (lumaWeightR*float64(r) + lumaWeightG*float64(g) + lumaWeightB*float64(b)) / 257.0
		}
	default:
		for i := 0; i < width; i++ {
			r, g, b, _ := img.At(minX+i, y).RGBA()
			dst[i] = (lumaWeightR*float64(r) + lumaWeightG*float64(g) + lumaWeightB*float64(b)) / 257.0
		}
	}
}

func resample1D(src, dst []float64) {
	srcLen := len(src)
	dstLen := len(dst)
	if srcLen == dstLen {
		copy(dst, src)
		return
	}
	if srcLen > dstLen {
		// 面积平均下采样：精确积分每个目标像素覆盖的源区间。
		scale := float64(srcLen) / float64(dstLen)
		for i := 0; i < dstLen; i++ {
			x0 := float64(i) * scale
			x1 := float64(i+1) * scale
			j0 := int(math.Floor(x0))
			j1 := int(math.Ceil(x1))
			if j1 > srcLen {
				j1 = srcLen
			}
			sum := 0.0
			weightSum := 0.0
			for j := j0; j < j1; j++ {
				lo := math.Max(x0, float64(j))
				hi := math.Min(x1, float64(j+1))
				if hi > lo {
					w := hi - lo
					sum += src[j] * w
					weightSum += w
				}
			}
			if weightSum > 0 {
				dst[i] = sum / weightSum
			} else {
				dst[i] = 0
			}
		}
		return
	}
	// 线性插值上采样（用于尺寸小于 9×8 或 32×32 的极小图像）。
	if srcLen == 1 {
		for i := range dst {
			dst[i] = src[0]
		}
		return
	}
	scale := float64(srcLen-1) / float64(dstLen-1)
	for i := 0; i < dstLen; i++ {
		pos := float64(i) * scale
		lo := int(math.Floor(pos))
		hi := lo + 1
		if hi >= srcLen {
			hi = srcLen - 1
		}
		t := pos - float64(lo)
		dst[i] = src[lo]*(1-t) + src[hi]*t
	}
}
