package perceptualhash

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

// sampleLosslessWebPHex 为 16x16 非单调色块纹理图的标准无损 VP8L WebP 字节（RIFF...WEBPVP8L，由 ffmpeg libwebp -lossless 1 生成）。
const sampleLosslessWebPHex = "5249464684000000574542505650384c770000002f0fc003007fa02400d0a602f68740a361a7369a108bb1246ada368202e19ecc4572fc41dd64988da422ac3fc2b10dc1bde63ffe7fa8494fc0330d66cc34dcc30193014c063031a08a6c1b2aa8a0820a2aa8a0820a2aa8a0820a2aa8a082df1be1dc88fe4720b1c9d62bd7c5cbfa77f3215a1f7e74263a00"

// sampleLossyWebPHex 为 32x32 合成纹理图的标准有损 VP8 WebP 字节（模拟 Phase 2 libwebp 缩略图）。
const sampleLossyWebPHex = "5249464692010000574542505650382086010000100b009d012a200020003e51208c4423a221180400380504b6004e9942381bcaff06bf23b9f3e26e481f204c1aff9cea01e25ffa4bc119d401cf8dfb1df059fb23e85b8001eb53330bde319b02efa0246a3150bfc891959af590aecff5fbdc5c0000fefffe2f383f817fa014b841a2ab3f7cb4b11379e64e1a6ec9826597c51d4d21b0bddf1fed4ac2cd02b21633b47d089fff740bb77ae15f928941d89e74ac7e0ccac6fdf0d71c15dba67dd90956f8cd5118fe4e59537a15f9175a764de0c06741d6d08e6a3683fbab0dd6aaa35cb2c8c0f90f29d8c41d03ba1c18974b0a79e1baa3277292cfe43a808087465c969dad012913a8d1b078a0d9beff69b40240b328396c1594e73ca75f09ce64ebe2aeaf35f18b613bc980e0c8db3797c6f20c2d19158601d749ceb048d5df34806eb53c45b6421d6e5f40bd1818b34b3ed2109e6e289aa757f6e2b72c23d4f89990180d139bd91f213c42a7181506d7da174adf92894c0f747a5a5f8332b1bf7c35c70fa8b6737fdf7a23a28ac9765a1461f54c3ce6000000"

func makeRichPatternImage(w, h int, brightnessDelta int, contrast float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		ny := float64(y) / float64(h)
		for x := 0; x < w; x++ {
			nx := float64(x) / float64(w)
			// 组合低频平滑几何与色块，确保 dHash/pHash 对轻度缩放/压缩/亮度微调稳健。
			rBase := 128 + 80*math.Sin(nx*math.Pi*2.0) + 35*math.Cos(ny*math.Pi*3.0)
			gBase := 128 + 70*math.Cos((nx+ny)*math.Pi*1.5)
			bBase := 128 + 75*math.Sin((nx*2.0-ny)*math.Pi*2.0)
			if nx > 0.25 && nx < 0.6 && ny > 0.2 && ny < 0.7 {
				rBase += 40
				gBase -= 30
			}
			apply := func(v float64) uint8 {
				adj := (v-128)*contrast + 128 + float64(brightnessDelta)
				if adj < 0 {
					return 0
				}
				if adj > 255 {
					return 255
				}
				return uint8(math.Round(adj))
			}
			img.SetRGBA(x, y, color.RGBA{R: apply(rBase), G: apply(gBase), B: apply(bBase), A: 255})
		}
	}
	return img
}

func TestComputeGoldenVectors(t *testing.T) {
	// 1. 纯色图：零梯度且零交流能量，稳定输出全 0。
	solid := image.NewGray(image.Rect(0, 0, 64, 64))
	for i := range solid.Pix {
		solid.Pix[i] = 128
	}
	if dh, ph := Compute(solid); dh != 0 || ph != 0 {
		t.Fatalf("纯色图哈希应为 (0, 0), got (%#016x, %#016x)", dh, ph)
	}

	// 2. 严格递增水平渐变：dHash 恒为 0x0000000000000000。
	inc := image.NewGray(image.Rect(0, 0, 90, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 90; x++ {
			inc.SetGray(x, y, color.Gray{Y: uint8(x * 2)})
		}
	}
	if dh, _ := Compute(inc); dh != 0x0000000000000000 {
		t.Fatalf("递增水平渐变 dHash = %#016x, want 0x0000000000000000", dh)
	}

	// 3. 严格递减水平渐变：dHash 恒为 0xffffffffffffffff。
	dec := image.NewGray(image.Rect(0, 0, 90, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 90; x++ {
			dec.SetGray(x, y, color.Gray{Y: uint8((89 - x) * 2)})
		}
	}
	if dh, _ := Compute(dec); dh != 0xffffffffffffffff {
		t.Fatalf("递减水平渐变 dHash = %#016x, want 0xffffffffffffffff", dh)
	}

	// 4. 90×80 左白右黑解析向量：每行 9 列为 [255,255,255,255,127.5,0,0,0,0]，dHash=0x1818181818181818。
	half := image.NewGray(image.Rect(0, 0, 90, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 45; x++ {
			half.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	if dh, _ := Compute(half); dh != 0x1818181818181818 {
		t.Fatalf("左白右黑 dHash = %#016x, want 0x1818181818181818", dh)
	}

	// 5. 32×32 确定性二维图案黄金向量（dHash 与 pHash 全 64 位锁定，且 pHash DC 位 bit 63 恒为 0）。
	pat := image.NewGray(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			v := uint8((x*x*3 + y*y*5 + x*y*7 + x*17 + y*29) % 256)
			pat.SetGray(x, y, color.Gray{Y: v})
		}
	}
	gotD, gotP := Compute(pat)
	const (
		wantD uint64 = 0x5466b94a97e5d6a5
		wantP uint64 = 0x3740eb9ba1668d51
	)
	if gotD != wantD || gotP != wantP {
		t.Fatalf("黄金向量漂移: got (d=%#016x, p=%#016x), want (d=%#016x, p=%#016x)", gotD, gotP, wantD, wantP)
	}
	if gotP&(1<<63) != 0 {
		t.Fatalf("pHash 直流最高位 bit 63 必须恒为 0: %#016x", gotP)
	}
}

func TestComputeRobustnessAndSeparation(t *testing.T) {
	base := makeRichPatternImage(512, 384, 0, 1.0)
	baseD, baseP := Compute(base)

	// 1. 同图 0 距。
	sameD, sameP := Compute(base)
	if HammingDistance(baseD, sameD) != 0 || HammingDistance(baseP, sameP) != 0 {
		t.Fatalf("同图距离应为 (0, 0)")
	}

	// 2. 轻度缩放（512×384 → 256×192）近距。
	resized := makeRichPatternImage(256, 192, 0, 1.0)
	resD, resP := Compute(resized)
	if d, p := HammingDistance(baseD, resD), HammingDistance(baseP, resP); d > 4 || p > 4 {
		t.Fatalf("轻度缩放距离过大: d=%d p=%d", d, p)
	}

	// 3. JPEG 有损压缩（quality=55）近距。
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, base, &jpeg.Options{Quality: 55}); err != nil {
		t.Fatal(err)
	}
	jpgImg, err := DecodeThumbnail(bytes.NewReader(jpgBuf.Bytes()))
	if err != nil {
		t.Fatalf("解码 JPEG 失败: %v", err)
	}
	jpgD, jpgP := Compute(jpgImg)
	if d, p := HammingDistance(baseD, jpgD), HammingDistance(baseP, jpgP); d > 4 || p > 4 {
		t.Fatalf("JPEG 压缩后距离过大: d=%d p=%d", d, p)
	}

	// 4. 亮度与对比度微调近距。
	bright := makeRichPatternImage(512, 384, 18, 0.92)
	brD, brP := Compute(bright)
	if d, p := HammingDistance(baseD, brD), HammingDistance(baseP, brP); d > 4 || p > 6 {
		t.Fatalf("亮度微调后距离过大: d=%d p=%d", d, p)
	}

	// 5. 完全不同结构（垂直反相条纹）应远距。
	other := image.NewRGBA(image.Rect(0, 0, 512, 384))
	for y := 0; y < 384; y++ {
		for x := 0; x < 512; x++ {
			v := uint8(240)
			if ((x/32)+(y/24))%2 == 0 {
				v = 15
			}
			other.SetRGBA(x, y, color.RGBA{R: v, G: 255 - v, B: v / 2, A: 255})
		}
	}
	othD, othP := Compute(other)
	if d, p := HammingDistance(baseD, othD), HammingDistance(baseP, othP); d <= DefaultMaxDhashDistance && p <= DefaultMaxPhashDistance {
		t.Fatalf("不同图案不应落在默认相似阈值内: d=%d p=%d", d, p)
	}
}

func TestDecodeThumbnailWebPJPEGPNGAndLimits(t *testing.T) {
	// 1. WebP 无损 VP8L 与有损 VP8 均可纯 Go 解码。
	for name, rawHex := range map[string]string{
		"webp-lossless": sampleLosslessWebPHex,
		"webp-lossy":    sampleLossyWebPHex,
	} {
		raw, err := hex.DecodeString(rawHex)
		if err != nil {
			t.Fatal(err)
		}
		img, err := DecodeThumbnail(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("解码 %s 失败: %v", name, err)
		}
		if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
			t.Fatalf("%s 尺寸异常: %v", name, img.Bounds())
		}
		d, p := Compute(img)
		if d == 0 && p == 0 {
			t.Fatalf("%s 纹理图不应产生全零指纹", name)
		}
	}

	// 2. PNG 解码。
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, makeRichPatternImage(64, 64, 0, 1.0)); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeThumbnail(bytes.NewReader(pngBuf.Bytes())); err != nil {
		t.Fatalf("解码 PNG 失败: %v", err)
	}

	// 3. 超大尺寸 PNG 头（5000×5000）须在 DecodeConfig 阶段即被拒绝，防 OOM。
	oversizedPNG := makeOversizedPNGHeader(5000, 5000)
	if _, err := DecodeThumbnail(bytes.NewReader(oversizedPNG)); !errors.Is(err, ErrImageDimensionsExceeded) {
		t.Fatalf("超大像素缩略图应返回 ErrImageDimensionsExceeded, got %v", err)
	}

	// 4. 非法数据拒绝。
	if _, err := DecodeThumbnail(bytes.NewReader([]byte("not-an-image"))); err == nil {
		t.Fatalf("非法字节流应返回错误")
	}
}

// makeOversizedPNGHeader 构造仅含 PNG 签名与合法 CRC32 的 IHDR 块最小字节头，用于验证 DecodeConfig 先行拦 OOM。
func makeOversizedPNGHeader(width, height uint32) []byte {
	var ihdr [17]byte
	copy(ihdr[0:4], "IHDR")
	binary.BigEndian.PutUint32(ihdr[4:8], width)
	binary.BigEndian.PutUint32(ihdr[8:12], height)
	copy(ihdr[12:17], []byte{8, 2, 0, 0, 0}) // 8-bit RGB

	var lenBuf, crcBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], 13) // IHDR data length
	// Go image/png.DecodeConfig 会校验 IHDR 块（类型+载荷 17 字节）的 IEEE CRC32，须写入真实校验和。
	binary.BigEndian.PutUint32(crcBuf[:], crc32.ChecksumIEEE(ihdr[:]))

	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	buf.Write(lenBuf[:])
	buf.Write(ihdr[:])
	buf.Write(crcBuf[:])
	return buf.Bytes()
}

func TestInt64BitPatternRoundTrip(t *testing.T) {
	values := []uint64{0, 1, 0x7fffffffffffffff, 0x8000000000000000, 0xffffffffffffffff, 0xdeadbeefcafebabe}
	for _, want := range values {
		got := Int64ToUint64(Uint64ToInt64(want))
		if got != want {
			t.Fatalf("位模式往返失真: got %#016x, want %#016x", got, want)
		}
	}
}

type genericImageWrapper struct {
	image.Image
}

// TestComputeYCbCrMatchesGenericPath 锁定 *image.YCbCr 快路径（WebP/JPEG 缩略图主路径）
// 与通用 img.At().RGBA() 路径输出 64 位 dHash/pHash 逐位一致，绝不引起 AlgoVersion 漂移。
func TestComputeYCbCrMatchesGenericPath(t *testing.T) {
	// 1. 有损 VP8 WebP（解码为 *image.YCbCr）。
	lossyBytes, err := hex.DecodeString(sampleLossyWebPHex)
	if err != nil {
		t.Fatalf("解码测试十六进制失败: %v", err)
	}
	webpImg, err := DecodeThumbnail(bytes.NewReader(lossyBytes))
	if err != nil {
		t.Fatalf("解码有损 WebP 失败: %v", err)
	}
	if _, ok := webpImg.(*image.YCbCr); !ok {
		t.Fatalf("期望有损 WebP 解码为 *image.YCbCr，实际 %T", webpImg)
	}
	fastD, fastP := Compute(webpImg)
	genD, genP := Compute(genericImageWrapper{webpImg})
	if fastD != genD || fastP != genP {
		t.Fatalf("WebP YCbCr 快路径与通用路径输出不一致: fast=(%#016x,%#016x) generic=(%#016x,%#016x)",
			fastD, fastP, genD, genP)
	}

	// 2. JPEG（解码为 *image.YCbCr）。
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, makeRichPatternImage(256, 192, 0, 1.0), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	jpgImg, err := DecodeThumbnail(bytes.NewReader(jpgBuf.Bytes()))
	if err != nil {
		t.Fatalf("解码 JPEG 失败: %v", err)
	}
	fastD, fastP = Compute(jpgImg)
	genD, genP = Compute(genericImageWrapper{jpgImg})
	if fastD != genD || fastP != genP {
		t.Fatalf("JPEG YCbCr 快路径与通用路径输出不一致: fast=(%#016x,%#016x) generic=(%#016x,%#016x)",
			fastD, fastP, genD, genP)
	}

	// 3. 逐像素断言 extractLumaRow 在非灰 Cb/Cr != 0x80 样本上与通用路径零误差（含 0x7f,0x7f,0x7f 经典差异点）。
	sample := image.NewYCbCr(image.Rect(0, 0, 8, 2), image.YCbCrSubsampleRatio444)
	cases := [][3]uint8{
		{0x7f, 0x7f, 0x7f}, {0x00, 0x00, 0xff}, {0xff, 0xff, 0x00}, {0x42, 0x99, 0x63},
		{0xc8, 0x37, 0xb1}, {0x10, 0x80, 0x80}, {0x91, 0x20, 0xe0}, {0xfe, 0x7f, 0x81},
	}
	for i, c := range cases {
		sample.Y[i], sample.Cb[i], sample.Cr[i] = c[0], c[1], c[2]
	}
	fastRow := make([]float64, 8)
	genRow := make([]float64, 8)
	extractLumaRow(sample, 0, 0, 8, fastRow)
	extractLumaRow(genericImageWrapper{sample}, 0, 0, 8, genRow)
	for i := range fastRow {
		if fastRow[i] != genRow[i] {
			t.Fatalf("extractLumaRow[%d] 与通用路径存在精度漂移: fast=%v generic=%v", i, fastRow[i], genRow[i])
		}
	}
}
