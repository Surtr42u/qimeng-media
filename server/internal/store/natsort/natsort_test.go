package natsort

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestNaturalOrderingMatrix 覆盖 1/2/10/100、前导零、组图半/全角页码、中英混合、
// ASCII 大小写、超大整数（> uint64）、空串与纯符号的预期自然序。
func TestNaturalOrderingMatrix(t *testing.T) {
	cases := []struct {
		name  string
		input []string
		want  []string
	}{
		{
			name:  "数字自然序_1_2_10_100",
			input: []string{"100.jpg", "2.jpg", "10.jpg", "1.jpg", "0.jpg", "9.jpg"},
			want:  []string{"0.jpg", "1.jpg", "2.jpg", "9.jpg", "10.jpg", "100.jpg"},
		},
		{
			name:  "前导零确定性排序",
			input: []string{"2.jpg", "1.jpg", "001.jpg", "01.jpg", "00.jpg", "0.jpg"},
			want:  []string{"0.jpg", "00.jpg", "001.jpg", "01.jpg", "1.jpg", "2.jpg"},
		},
		{
			name:  "组图半角括号页码",
			input: []string{"朱诺 1 (10).jpg", "朱诺 1 (2).jpg", "朱诺 1 (1).jpg", "朱诺 1 (100).jpg"},
			want:  []string{"朱诺 1 (1).jpg", "朱诺 1 (2).jpg", "朱诺 1 (10).jpg", "朱诺 1 (100).jpg"},
		},
		{
			name:  "组图全角括号页码",
			input: []string{"朱诺 1（10）.jpg", "朱诺 1（2）.jpg", "朱诺 1（1）.jpg", "朱诺 1（12）.jpg"},
			want:  []string{"朱诺 1（1）.jpg", "朱诺 1（2）.jpg", "朱诺 1（10）.jpg", "朱诺 1（12）.jpg"},
		},
		{
			name:  "中英混合编号",
			input: []string{"朱诺 10.jpg", "朱诺 2.jpg", "朱诺 1.jpg", "朱诺 100.jpg", "DVA 10.mp4", "DVA 2.mp4"},
			want:  []string{"DVA 2.mp4", "DVA 10.mp4", "朱诺 1.jpg", "朱诺 2.jpg", "朱诺 10.jpg", "朱诺 100.jpg"},
		},
		{
			name:  "ASCII大小写不敏感与原名tie-break",
			input: []string{"b1.jpg", "A10.jpg", "a2.jpg", "a10.jpg", "A2.jpg", "B2.jpg"},
			want:  []string{"A2.jpg", "a2.jpg", "A10.jpg", "a10.jpg", "b1.jpg", "B2.jpg"},
		},
		{
			name: "超大整数超过uint64不溢出",
			input: []string{
				"id_100000000000000000000.jpg", // 21 位
				"id_99999999999999999999.jpg",  // 20 位 (> uint64 max)
				"id_18446744073709551616.jpg",  // 2^64
				"id_18446744073709551615.jpg",  // 2^64 - 1
				"id_99999999.jpg",              // 8 位
				"id_100000000.jpg",             // 9 位
				"id_999999999.jpg",             // 9 位
				"id_1000000000.jpg",            // 10 位
			},
			want: []string{
				"id_99999999.jpg",
				"id_100000000.jpg",
				"id_999999999.jpg",
				"id_1000000000.jpg",
				"id_18446744073709551615.jpg",
				"id_18446744073709551616.jpg",
				"id_99999999999999999999.jpg",
				"id_100000000000000000000.jpg",
			},
		},
		{
			name:  "空串与纯符号",
			input: []string{"b", "a", "-", "!", "", "1", "10", "2", "_"},
			want:  []string{"", "!", "-", "1", "2", "10", "_", "a", "b"},
		},
		{
			name:  "数字后接不同后缀不跨段串扰",
			input: []string{"10a", "1z", "2a", "100", "10"},
			want:  []string{"1z", "2a", "10", "10a", "100"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			byCompare := slices.Clone(tc.input)
			slices.SortFunc(byCompare, Compare)
			if !slices.Equal(byCompare, tc.want) {
				t.Errorf("Compare 排序 = %q，期望 %q", byCompare, tc.want)
			}

			byKey := slices.Clone(tc.input)
			slices.SortFunc(byKey, func(a, b string) int {
				return strings.Compare(Key(a), Key(b))
			})
			if !slices.Equal(byKey, tc.want) {
				t.Errorf("Key 排序 = %q，期望 %q", byKey, tc.want)
			}
		})
	}
}

// TestCompareAndKeyFullPairwiseEquivalence 对全矩阵样本（含控制字节、前导零、超大数、
// 大小写、全半角括号与 CJK）逐对验证 Compare 与 strings.Compare(Key(a), Key(b))
// 100% 严格等价，同时校验全序性、单射性、零 NUL 字节与 UTF-8 / JSON 往返安全。
func TestCompareAndKeyFullPairwiseEquivalence(t *testing.T) {
	samples := []string{
		"",
		"\x00",
		"\x01",
		"\x02",
		"\x00a",
		"\x01a",
		"\x02a",
		"\x02\x00",
		"\x03",
		" ",
		"!",
		"0",
		"00",
		"000",
		"0.jpg",
		"00.jpg",
		"001.jpg",
		"01.jpg",
		"1.jpg",
		"01a",
		"1a",
		"1b",
		"1z",
		"2.jpg",
		"9.jpg",
		"10.jpg",
		"10a",
		"99.jpg",
		"100.jpg",
		"99999999",
		"100000000",
		"999999999",
		"1000000000",
		"18446744073709551615",
		"18446744073709551616",
		"999999999999999999999999999999",
		"1000000000000000000000000000000",
		strings.Repeat("9", 105),
		"1" + strings.Repeat("0", 105),
		"A",
		"a",
		"A2.jpg",
		"a2.jpg",
		"A02.jpg",
		"a02.jpg",
		"A10.jpg",
		"a10.jpg",
		"B1.jpg",
		"b1.jpg",
		"朱诺 1.jpg",
		"朱诺 1 (2).jpg",
		"朱诺 1 (10).jpg",
		"朱诺 1（2）.jpg",
		"朱诺 1（10）.jpg",
		"朱诺 2.jpg",
		"朱诺 10.jpg",
	}

	keys := make([]string, len(samples))
	seenKeys := make(map[string]string, len(samples))
	for i, s := range samples {
		k := Key(s)
		keys[i] = k
		if k == "" {
			t.Fatalf("Key(%q) 返回空串（会破坏游标非空判定）", s)
		}
		if strings.IndexByte(k, 0) >= 0 {
			t.Fatalf("Key(%q) 包含 NUL 字节: %q", s, k)
		}
		if utf8.ValidString(s) && !utf8.ValidString(k) {
			t.Fatalf("Key(%q) 不是合法 UTF-8: %q", s, k)
		}
		if prev, dup := seenKeys[k]; dup && prev != s {
			t.Fatalf("不同输入产生相同 Key: %q 与 %q -> %q", prev, s, k)
		}
		seenKeys[k] = s

		// 校验 JSON + base64 游标往返完全无损。
		if utf8.ValidString(s) {
			payload, err := json.Marshal(struct {
				K string `json:"k"`
			}{K: k})
			if err != nil {
				t.Fatalf("JSON Marshal Key(%q) 失败: %v", s, err)
			}
			encoded := base64.RawURLEncoding.EncodeToString(payload)
			raw, err := base64.RawURLEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatalf("base64 Decode 失败: %v", err)
			}
			var decoded struct {
				K string `json:"k"`
			}
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("JSON Unmarshal Key(%q) 失败: %v", s, err)
			}
			if decoded.K != k {
				t.Fatalf("游标往返后 Key 漂移: orig=%q got=%q", k, decoded.K)
			}
		}
	}

	for i, a := range samples {
		for j, b := range samples {
			gotCmp := Compare(a, b)
			gotKey := strings.Compare(keys[i], keys[j])
			if gotCmp != gotKey {
				t.Errorf("Compare(%q, %q) = %d，但 strings.Compare(Key) = %d (keyA=%q keyB=%q)",
					a, b, gotCmp, gotKey, keys[i], keys[j])
			}
			if a == b && gotCmp != 0 {
				t.Errorf("自反性失败: Compare(%q, %q) = %d", a, b, gotCmp)
			}
			if a != b && gotCmp == 0 {
				t.Errorf("单射性失败: Compare(%q, %q) = 0", a, b)
			}
		}
	}
}

// TestSQLiteFunctionAndKeysetPagination 验证 qimeng_natural_sort_key 在内存 SQLite
// 中的注册、NULL 透传、与 Go Compare 同序，以及 ASC/DESC 双方向 Keyset 游标分页不漏行不重复。
func TestSQLiteFunctionAndKeysetPagination(t *testing.T) {
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("打开内存 SQLite 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// NULL 透传校验。
	var nullKey sql.NullString
	if err := conn.QueryRow("SELECT qimeng_natural_sort_key(NULL)").Scan(&nullKey); err != nil {
		t.Fatalf("NULL 调用失败: %v", err)
	}
	if nullKey.Valid {
		t.Fatalf("NULL 调用期望返回 NULL，得到 %q", nullKey.String)
	}

	if _, err := conn.Exec(`CREATE TABLE test_assets (asset_id TEXT PRIMARY KEY, file_name TEXT NOT NULL)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}

	type row struct {
		id   string
		name string
	}
	seed := []row{
		{"id-01", "朱诺 10.jpg"},
		{"id-02", "朱诺 2.jpg"},
		{"id-03", "朱诺 1.jpg"},
		{"id-04", "朱诺 1 (10).jpg"},
		{"id-05", "朱诺 1 (2).jpg"},
		{"id-06", "朱诺 1（2）.jpg"},
		{"id-07", "朱诺 1（10）.jpg"},
		{"id-08", "01.jpg"},
		{"id-09", "1.jpg"},
		{"id-10", "1.jpg"}, // 同文件名不同 asset_id，验证 (sort_key, asset_id) tie-break
		{"id-11", "A2.jpg"},
		{"id-12", "a2.jpg"},
		{"id-13", "a10.jpg"},
		{"id-14", "id_99999999999999999999.jpg"},
		{"id-15", "id_100000000000000000000.jpg"},
	}
	for _, r := range seed {
		if _, err := conn.Exec(`INSERT INTO test_assets (asset_id, file_name) VALUES (?, ?)`, r.id, r.name); err != nil {
			t.Fatalf("插入测试行失败: %v", err)
		}
	}

	wantAsc := slices.Clone(seed)
	slices.SortFunc(wantAsc, func(a, b row) int {
		if c := Compare(a.name, b.name); c != 0 {
			return c
		}
		return strings.Compare(a.id, b.id)
	})
	wantDesc := slices.Clone(wantAsc)
	slices.Reverse(wantDesc)

	paginate := func(asc bool, pageSize int) []row {
		t.Helper()
		op := "<"
		dir := "DESC"
		if asc {
			op = ">"
			dir = "ASC"
		}
		query := fmt.Sprintf(`
			SELECT asset_id, file_name, qimeng_natural_sort_key(file_name) AS sort_key
			FROM test_assets
			WHERE (?1 IS NULL
				OR qimeng_natural_sort_key(file_name) %s ?1
				OR (qimeng_natural_sort_key(file_name) = ?1 AND asset_id %s ?2))
			ORDER BY sort_key %s, asset_id %s
			LIMIT ?3
		`, op, op, dir, dir)

		var got []row
		var curKey, curID sql.NullString
		for page := 0; page < 20; page++ {
			rows, err := conn.Query(query, curKey, curID, pageSize)
			if err != nil {
				t.Fatalf("分页查询(asc=%v)失败: %v", asc, err)
			}
			var count int
			var lastKey, lastID string
			for rows.Next() {
				var r row
				var sk string
				if err := rows.Scan(&r.id, &r.name, &sk); err != nil {
					_ = rows.Close()
					t.Fatalf("扫描分页行失败: %v", err)
				}
				got = append(got, r)
				lastKey, lastID = sk, r.id
				count++
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				t.Fatalf("遍历分页行失败: %v", err)
			}
			_ = rows.Close()
			if count < pageSize {
				break
			}
			// 模拟服务端 JSON + base64 游标编码往返。
			b, err := json.Marshal(struct {
				K string `json:"k"`
				I string `json:"i"`
			}{K: lastKey, I: lastID})
			if err != nil {
				t.Fatalf("编码游标失败: %v", err)
			}
			var decoded struct {
				K string `json:"k"`
				I string `json:"i"`
			}
			if err := json.Unmarshal(b, &decoded); err != nil {
				t.Fatalf("解码游标失败: %v", err)
			}
			curKey = sql.NullString{String: decoded.K, Valid: true}
			curID = sql.NullString{String: decoded.I, Valid: true}
		}
		return got
	}

	for _, pageSize := range []int{1, 2, 3, 5, 20} {
		gotAsc := paginate(true, pageSize)
		if !slices.Equal(gotAsc, wantAsc) {
			t.Fatalf("ASC pageSize=%d 顺序不符:\ngot  = %+v\nwant = %+v", pageSize, gotAsc, wantAsc)
		}
		gotDesc := paginate(false, pageSize)
		if !slices.Equal(gotDesc, wantDesc) {
			t.Fatalf("DESC pageSize=%d 顺序不符:\ngot  = %+v\nwant = %+v", pageSize, gotDesc, wantDesc)
		}
	}
}
