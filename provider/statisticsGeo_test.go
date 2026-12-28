package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/csv"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
)

func init() {
	// 单元测试不得因缺失文件触发真实外网下载。
	statGeoAutoDownloadOnMiss = false
}

// ===== ip2region region 解析 =====

func TestStatParseIp2RegionRegion(t *testing.T) {
	cases := []struct {
		raw     string
		country string
		region  string
		city    string
	}{
		{"中国|0|广东省|深圳市|电信", "中国", "广东省", "深圳市"},
		{"美国|0|加利福尼亚州|洛杉矶|CloudFlare", "美国", "加利福尼亚州", "洛杉矶"},
		{"美国|0|0|0|Google", "美国", "", ""},
		{"0|0|0|0|0", "", "", ""},
		{"", "", "", ""},
		{"   ", "", "", ""},
		{"日本|关东地方|东京都|东京|ISP", "日本", "东京都", "东京"},
		// 段数不足：省份/城市缺省为空，不 panic。
		{"新加坡|0", "新加坡", "", ""},
		{"甲|乙|丙", "甲", "丙", ""},
		// 首尾空白与空字段。
		{" 中国 | 0 | 广东省 | 深圳市 | 电信 ", "中国", "广东省", "深圳市"},
		{"中国||广东省||电信", "中国", "广东省", ""},
		// 新版 v3 自带数据：国家|省份|城市|ISP|iso-alpha2（取 0/1/2）。
		{"中国|北京市|北京市|0|CN", "中国", "北京市", "北京市"},
		{"中国|江苏省|南京市|南京新锋信息|CN", "中国", "江苏省", "南京市"},
		{"United States|California|Mountain View|Google LLC|US", "United States", "California", "Mountain View"},
		{"美国|0|0|Level3|US", "美国", "", ""},
		{"澳大利亚|Queensland|Brisbane|0|AU", "澳大利亚", "Queensland", "Brisbane"},
	}
	for _, tc := range cases {
		country, region, city := statParseIp2RegionRegion(tc.raw)
		if country != tc.country || region != tc.region || city != tc.city {
			t.Errorf("parse(%q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.raw, country, region, city, tc.country, tc.region, tc.city)
		}
	}
}

// ===== 合成 xdb（256 header + 256×256×8 向量索引 + 14 字节段索引 + data） =====

type statTestXDBRegion struct {
	start  uint32
	end    uint32
	region string
}

func statTestIP(s string) uint32 {
	parsed := net.ParseIP(s).To4()
	if parsed == nil {
		panic("invalid test ip: " + s)
	}
	return binary.BigEndian.Uint32(parsed)
}

func maskStatIPTestParse(s string) []byte {
	parsed := net.ParseIP(s).To4()
	if parsed == nil {
		return nil
	}
	return parsed
}

// statTestBuildXDB 构造最小合法 ip2region v2 xdb buffer。
// order 决定段索引里 start/end 的字节序（标准 xdb 为小端数值，见 xdb/searcher.go）。
func statTestBuildXDB(t *testing.T, order binary.ByteOrder, structVer, ipVer uint16, regions []statTestXDBRegion) []byte {
	t.Helper()
	const headerLen = 256
	const vectorLen = 256 * 256 * 8
	const segLen = 14
	segBase := headerLen + vectorLen

	buckets := map[int][]statTestXDBRegion{}
	for _, r := range regions {
		key := int(r.start >> 16)
		buckets[key] = append(buckets[key], r)
	}
	keys := make([]int, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}

	dataOff := segBase + len(regions)*segLen
	segBuf := make([]byte, len(regions)*segLen)
	var dataBuf bytes.Buffer
	type span struct{ sPtr, ePtr uint32 }
	spans := map[int]span{}
	cursor := 0
	for _, key := range keys {
		list := buckets[key]
		for i := 0; i < len(list); i++ {
			for j := i + 1; j < len(list); j++ {
				if list[j].start < list[i].start {
					list[i], list[j] = list[j], list[i]
				}
			}
		}
		sPtr := segBase + cursor*segLen
		for _, r := range list {
			seg := segBuf[cursor*segLen : cursor*segLen+segLen]
			order.PutUint32(seg[0:4], r.start)
			order.PutUint32(seg[4:8], r.end)
			binary.LittleEndian.PutUint16(seg[8:10], uint16(len(r.region)))
			binary.LittleEndian.PutUint32(seg[10:14], uint32(dataOff+dataBuf.Len()))
			dataBuf.WriteString(r.region)
			cursor++
		}
		spans[key] = span{sPtr: uint32(sPtr), ePtr: uint32(segBase + cursor*segLen)}
	}

	buf := make([]byte, dataOff+dataBuf.Len())
	binary.LittleEndian.PutUint16(buf[0:2], structVer)
	binary.LittleEndian.PutUint16(buf[2:4], 1) // index policy
	binary.LittleEndian.PutUint16(buf[16:18], ipVer)
	binary.LittleEndian.PutUint16(buf[18:20], 4)
	for key, sp := range spans {
		off := headerLen + key*8
		binary.LittleEndian.PutUint32(buf[off:off+4], sp.sPtr)
		binary.LittleEndian.PutUint32(buf[off+4:off+8], sp.ePtr)
	}
	copy(buf[segBase:dataOff], segBuf)
	copy(buf[dataOff:], dataBuf.Bytes())
	return buf
}

func statTestXDBSample() []statTestXDBRegion {
	return []statTestXDBRegion{
		{start: statTestIP("1.2.3.0"), end: statTestIP("1.2.3.255"), region: "中国|0|广东省|深圳市|电信"},
		{start: statTestIP("1.2.4.0"), end: statTestIP("1.2.4.255"), region: "美国|0|加利福尼亚州|洛杉矶|CloudFlare"},
		{start: statTestIP("8.8.8.0"), end: statTestIP("8.8.8.255"), region: "美国|0|0|0|Google"},
		{start: statTestIP("10.1.2.0"), end: statTestIP("10.1.2.255"), region: "内网|0|测试省|测试市|ISP"},
		{start: statTestIP("203.0.113.0"), end: statTestIP("203.0.113.255"), region: "中国|0|北京市|北京市|电信"},
	}
}

func TestStatIp2RegionSyntheticLookup(t *testing.T) {
	lookups := []struct {
		ip      string
		country string
		region  string
		city    string
	}{
		{"1.2.3.5", "中国", "广东省", "深圳市"},
		{"1.2.3.0", "中国", "广东省", "深圳市"},
		{"1.2.3.255", "中国", "广东省", "深圳市"},
		{"1.2.4.200", "美国", "加利福尼亚州", "洛杉矶"},
		{"8.8.8.8", "美国", "", ""},
		{"203.0.113.45", "中国", "北京市", "北京市"},
		// 同桶内无覆盖 / 空桶：返回空。
		{"1.2.9.9", "", "", ""},
		{"9.9.9.9", "", "", ""},
		{"1.3.3.3", "", "", ""},
	}

	variants := []struct {
		name      string
		order     binary.ByteOrder
		structVer uint16
		ipVer     uint16
	}{
		{"v2 小端数值（标准 xdb）", binary.LittleEndian, statIp2StructIPv4Only, 4},
		{"v3 小端数值（IPv4）", binary.LittleEndian, statIp2StructWithIP, 4},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "ip2region.xdb")
			if err := os.WriteFile(path, statTestBuildXDB(t, v.order, v.structVer, v.ipVer, statTestXDBSample()), 0o600); err != nil {
				t.Fatalf("write xdb: %v", err)
			}
			db, err := statIp2RegionLoad(path)
			if err != nil {
				t.Fatalf("load xdb: %v", err)
			}
			for _, tc := range lookups {
				country, region, city := db.LookupV4(maskStatIPTestParse(tc.ip))
				if country != tc.country || region != tc.region || city != tc.city {
					t.Errorf("%s lookup = (%q, %q, %q), want (%q, %q, %q)",
						tc.ip, country, region, city, tc.country, tc.region, tc.city)
				}
			}
		})
	}

	// 标准 xdb 的段索引实际是小端数值；这里同时验证「大端字节序写入」的
	// 非标准生成器也能被兜底识别（不影响上面对标准小端的断言）。
	t.Run("大端数值兜底", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "be.xdb")
		if err := os.WriteFile(path, statTestBuildXDB(t, binary.BigEndian, statIp2StructIPv4Only, 4, statTestXDBSample()), 0o600); err != nil {
			t.Fatalf("write xdb: %v", err)
		}
		db, err := statIp2RegionLoad(path)
		if err != nil {
			t.Fatalf("load xdb: %v", err)
		}
		for _, tc := range lookups {
			country, region, city := db.LookupV4(maskStatIPTestParse(tc.ip))
			if country != tc.country || region != tc.region || city != tc.city {
				t.Errorf("BE %s lookup = (%q, %q, %q), want (%q, %q, %q)",
					tc.ip, country, region, city, tc.country, tc.region, tc.city)
			}
		}
	})
}

// TestStatIp2RegionNewFormatLookup 验证 ip2region v3 自带 xdb 字段格式
// （国家|省份|城市|ISP|iso2）能正确解析；反向对照见 TestStatIp2RegionSyntheticLookup
// 里同样 v3 头但使用旧格式的用例（不能仅按 header 版本切换字段位置）。
func TestStatIp2RegionNewFormatLookup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ip2region_v4.xdb")
	regions := []statTestXDBRegion{
		{start: statTestIP("1.2.4.0"), end: statTestIP("1.2.4.255"), region: "中国|北京市|北京市|0|CN"},
		{start: statTestIP("8.8.8.0"), end: statTestIP("8.8.8.255"), region: "United States|California|Mountain View|Google LLC|US"},
		{start: statTestIP("114.114.114.0"), end: statTestIP("114.114.114.255"), region: "中国|江苏省|南京市|南京新锋信息|CN"},
		{start: statTestIP("1.1.1.0"), end: statTestIP("1.1.1.255"), region: "澳大利亚|0|0|0|AU"},
	}
	if err := os.WriteFile(path, statTestBuildXDB(t, binary.LittleEndian, statIp2StructWithIP, statIp2IPv4Version, regions), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := statIp2RegionLoad(path)
	if err != nil {
		t.Fatalf("load xdb: %v", err)
	}
	if !db.newFormat {
		t.Fatal("新版格式的 xdb 应被识别为 newFormat")
	}
	cases := []struct {
		ip      string
		country string
		region  string
		city    string
	}{
		{"1.2.4.8", "中国", "北京市", "北京市"},
		{"8.8.8.8", "United States", "California", "Mountain View"},
		{"114.114.114.114", "中国", "江苏省", "南京市"},
		{"1.1.1.1", "澳大利亚", "", ""},
	}
	for _, tc := range cases {
		country, region, city := db.LookupV4(maskStatIPTestParse(tc.ip))
		if country != tc.country || region != tc.region || city != tc.city {
			t.Errorf("new-format %s = (%q, %q, %q), want (%q, %q, %q)",
				tc.ip, country, region, city, tc.country, tc.region, tc.city)
		}
	}
}

func TestStatIp2RegionDegradeOnMissingOrBadFile(t *testing.T) {
	dir := t.TempDir()

	if _, err := statIp2RegionLoad(filepath.Join(dir, "missing.xdb")); err == nil {
		t.Fatal("缺失文件应返回错误（上层降级为空）")
	}
	short := filepath.Join(dir, "short.xdb")
	if err := os.WriteFile(short, []byte("tiny"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := statIp2RegionLoad(short); err == nil {
		t.Fatal("过短文件应返回错误")
	}

	good := statTestBuildXDB(t, binary.LittleEndian, statIp2StructIPv4Only, 4, statTestXDBSample())

	badVer := append([]byte(nil), good...)
	binary.LittleEndian.PutUint16(badVer[0:2], 9)
	badVerPath := filepath.Join(dir, "badver.xdb")
	if err := os.WriteFile(badVerPath, badVer, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := statIp2RegionLoad(badVerPath); err == nil {
		t.Fatal("未知结构版本应返回错误")
	}

	v6 := append([]byte(nil), good...)
	binary.LittleEndian.PutUint16(v6[0:2], statIp2StructWithIP)
	binary.LittleEndian.PutUint16(v6[16:18], 6)
	v6Path := filepath.Join(dir, "v6.xdb")
	if err := os.WriteFile(v6Path, v6, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := statIp2RegionLoad(v6Path); err == nil {
		t.Fatal("IPv6 xdb 应返回错误（只支持 IPv4）")
	}

	// 上层 lookupStatGeo：文件缺失/版本不符时降级为空，连续调用不 panic、不重复读盘报错。
	for i, path := range []string{filepath.Join(dir, "missing.xdb"), badVerPath, v6Path} {
		w := &Website{
			Id:     8001 + uint(i),
			System: &config.SystemConfig{Timezone: "UTC"},
			PluginStatistics: &config.PluginStatisticConfig{
				Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
				GeoIPBackend: config.StatisticGeoIPBackendIp2Region, GeoIPPath: path,
			},
		}
		for k := 0; k < 2; k++ {
			if c, r, city := w.lookupStatGeo("1.2.3.5"); c != "" || r != "" || city != "" {
				t.Fatalf("%s 降级应返回空，实得 (%q, %q, %q)", path, c, r, city)
			}
		}
	}
}

// ===== GeoLite2 CSV =====

func statTestWriteCSV(t *testing.T, path string, rows [][]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create csv %s: %v", path, err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	for _, row := range rows {
		if err := w.Write(row); err != nil {
			t.Fatalf("write csv %s: %v", path, err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		t.Fatalf("flush csv %s: %v", path, err)
	}
}

func statTestGeoLite2Fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	longCountry := strings.Repeat("长", 70)
	longCity := strings.Repeat("城", 68)
	statTestWriteCSV(t, filepath.Join(dir, statGeoLite2LocationsFile), [][]string{
		{"geoname_id", "locale_code", "continent_code", "continent_name", "country_iso_code", "country_name", "subdivision_1_iso_code", "subdivision_1_name", "subdivision_2_iso_code", "subdivision_2_name", "city_name", "metro_code", "time_zone", "is_in_european_union"},
		{"1001", "en", "Asia", "Asia", "CN", "China", "GD", "Guangdong", "", "", "Shenzhen", "", "Asia/Shanghai", "0"},
		{"1002", "en", "NA", "North America", "US", "United States", "CA", "California", "", "", "Los Angeles", "", "America/Los_Angeles", "0"},
		{"1003", "en", "NA", "North America", "US", "United States", "", "", "", "", "Some, Quoted City", "", "America/New_York", "0"},
		{"1004", "en", "AS", "Asia", "CN", longCountry, "", "", "", "", longCity, "", "Asia/Shanghai", "0"},
		{"1005", "en", "AS", "Asia", "CN", "  China  ", "", "  Guangdong  ", "", "", "  Shenzhen  ", "", "Asia/Shanghai", "0"},
	})
	statTestWriteCSV(t, filepath.Join(dir, statGeoLite2BlocksFile), [][]string{
		{"network", "geoname_id", "registered_country_geoname_id", "is_anonymous_proxy", "is_satellite_provider"},
		{"1.2.3.0/24", "1001", "", "0", "0"},
		// geoname_id 查不到位置时回退 registered_country_geoname_id。
		{"1.2.4.0/24", "1099", "1002", "0", "0"},
		// geoname_id 为空时回退 registered_country_geoname_id。
		{"1.2.5.0/24", "", "1002", "0", "0"},
		{"1.2.6.0/24", "1005", "", "0", "0"},
		{"8.8.8.0/24", "1003", "0", "0", "0"},
		{"198.51.100.0/24", "1004", "", "0", "0"},
		// 非法 CIDR / IPv6 行应被跳过。
		{"not-a-cidr", "1001", "", "0", "0"},
		{"2001:db8::/32", "1001", "", "0", "0"},
	})
	return dir
}

func TestStatGeoLite2CSVLookup(t *testing.T) {
	dir := statTestGeoLite2Fixture(t)
	db, err := statGeoLite2Load(dir)
	if err != nil {
		t.Fatalf("load geolite2: %v", err)
	}
	t.Run("普通命中", func(t *testing.T) {
		country, region, city := db.LookupV4(maskStatIPTestParse("1.2.3.45"))
		if country != "China" || region != "Guangdong" || city != "Shenzhen" {
			t.Fatalf("1.2.3.45 = (%q, %q, %q)", country, region, city)
		}
		for _, ip := range []string{"1.2.3.0", "1.2.3.255"} {
			country, region, city = db.LookupV4(maskStatIPTestParse(ip))
			if country != "China" || region != "Guangdong" || city != "Shenzhen" {
				t.Fatalf("%s 边界 = (%q, %q, %q)", ip, country, region, city)
			}
		}
	})
	t.Run("registered_country 回退", func(t *testing.T) {
		for _, ip := range []string{"1.2.4.10", "1.2.5.10"} {
			country, region, city := db.LookupV4(maskStatIPTestParse(ip))
			if country != "United States" || region != "California" || city != "Los Angeles" {
				t.Fatalf("%s = (%q, %q, %q)", ip, country, region, city)
			}
		}
	})
	t.Run("引号逗号与首尾空白", func(t *testing.T) {
		country, _, city := db.LookupV4(maskStatIPTestParse("8.8.8.8"))
		if country != "United States" || city != "Some, Quoted City" {
			t.Fatalf("8.8.8.8 = (%q, %q)", country, city)
		}
		c2, region2, city2 := db.LookupV4(maskStatIPTestParse("1.2.6.9"))
		if c2 != "China" || region2 != "Guangdong" || city2 != "Shenzhen" {
			t.Fatalf("1.2.6.9 去空白 = (%q, %q, %q)", c2, region2, city2)
		}
	})
	t.Run("字段截断 64 字符", func(t *testing.T) {
		country, _, city := db.LookupV4(maskStatIPTestParse("198.51.100.7"))
		if len([]rune(country)) != 64 || len([]rune(city)) != 64 {
			t.Fatalf("截断失败: country=%d city=%d runes", len([]rune(country)), len([]rune(city)))
		}
		if country != strings.Repeat("长", 64) || city != strings.Repeat("城", 64) {
			t.Fatalf("截断内容不符: %q / %q", country, city)
		}
	})
	t.Run("未命中返回空", func(t *testing.T) {
		for _, ip := range []string{"1.2.2.255", "1.2.9.9", "9.9.9.9"} {
			c, r, city := db.LookupV4(maskStatIPTestParse(ip))
			if c != "" || r != "" || city != "" {
				t.Fatalf("%s 应未命中，实得 (%q, %q, %q)", ip, c, r, city)
			}
		}
	})
}

func TestStatGeoLite2MissingDegrades(t *testing.T) {
	t.Run("目录不存在", func(t *testing.T) {
		w := &Website{
			Id:     8101,
			System: &config.SystemConfig{Timezone: "UTC"},
			PluginStatistics: &config.PluginStatisticConfig{
				Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
				GeoIPBackend: config.StatisticGeoIPBackendGeoLite2,
				GeoIPPath:    filepath.Join(t.TempDir(), "nope"),
			},
		}
		for k := 0; k < 2; k++ {
			if c, r, city := w.lookupStatGeo("1.2.3.45"); c != "" || r != "" || city != "" {
				t.Fatalf("目录缺失应降级为空，实得 (%q, %q, %q)", c, r, city)
			}
		}
	})

	t.Run("只缺 blocks 文件", func(t *testing.T) {
		dir := t.TempDir()
		statTestWriteCSV(t, filepath.Join(dir, statGeoLite2LocationsFile), [][]string{
			{"geoname_id", "country_name", "subdivision_1_name", "city_name"},
			{"1001", "China", "Guangdong", "Shenzhen"},
		})
		w := &Website{
			Id:     8102,
			System: &config.SystemConfig{Timezone: "UTC"},
			PluginStatistics: &config.PluginStatisticConfig{
				Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
				GeoIPBackend: config.StatisticGeoIPBackendGeoLite2, GeoIPPath: dir,
			},
		}
		if c, r, city := w.lookupStatGeo("1.2.3.45"); c != "" || r != "" || city != "" {
			t.Fatalf("缺 blocks 文件应降级为空，实得 (%q, %q, %q)", c, r, city)
		}
	})

	t.Run("CSV 非法降级", func(t *testing.T) {
		dir := t.TempDir()
		statTestWriteCSV(t, filepath.Join(dir, statGeoLite2LocationsFile), [][]string{
			{"not_geoname_id", "country_name"},
			{"x", "China"},
		})
		statTestWriteCSV(t, filepath.Join(dir, statGeoLite2BlocksFile), [][]string{
			{"network", "geoname_id"},
			{"1.2.3.0/24", "1001"},
		})
		if _, err := statGeoLite2Load(dir); err == nil {
			t.Fatal("缺 geoname_id 列应返回错误（上层降级为空）")
		}
		w := &Website{
			Id:     8103,
			System: &config.SystemConfig{Timezone: "UTC"},
			PluginStatistics: &config.PluginStatisticConfig{
				Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
				GeoIPBackend: config.StatisticGeoIPBackendGeoLite2, GeoIPPath: dir,
			},
		}
		if c, r, city := w.lookupStatGeo("1.2.3.45"); c != "" || r != "" || city != "" {
			t.Fatalf("非法 CSV 应降级为空，实得 (%q, %q, %q)", c, r, city)
		}
	})
}

func TestLookupStatGeoThroughWebsite(t *testing.T) {
	// ip2region 后端 + 公网/私网过滤。
	xdbPath := filepath.Join(t.TempDir(), "ip2region.xdb")
	if err := os.WriteFile(xdbPath, statTestBuildXDB(t, binary.LittleEndian, statIp2StructIPv4Only, 4, statTestXDBSample()), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &Website{
		Id:     8201,
		System: &config.SystemConfig{Timezone: "UTC"},
		PluginStatistics: &config.PluginStatisticConfig{
			Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
			GeoIPBackend: config.StatisticGeoIPBackendIp2Region, GeoIPPath: xdbPath,
		},
	}
	if c, r, city := w.lookupStatGeo("203.0.113.45"); c != "中国" || r != "北京市" || city != "北京市" {
		t.Fatalf("公网 IP 查询 = (%q, %q, %q)", c, r, city)
	}
	// 私网/环回/CGNAT/组播/保留/IPv6/非法/空 一律返回空（即使库里构造了对应段）。
	for _, ip := range []string{
		"10.1.2.3", "192.168.1.1", "127.0.0.1", "172.16.0.1", "169.254.1.1",
		"100.64.0.1", "224.0.0.1", "240.0.0.1", "0.0.0.0", "255.255.255.255",
		"240e:3b7:3272::1", "::1", "not-an-ip", "", "   ",
	} {
		if c, r, city := w.lookupStatGeo(ip); c != "" || r != "" || city != "" {
			t.Fatalf("非公网 IPv4 应返回空: %q -> (%q, %q, %q)", ip, c, r, city)
		}
	}

	// geolite2 后端：公网命中、私网返回空。
	geoDir := statTestGeoLite2Fixture(t)
	w2 := &Website{
		Id:     8202,
		System: &config.SystemConfig{Timezone: "UTC"},
		PluginStatistics: &config.PluginStatisticConfig{
			Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
			GeoIPBackend: config.StatisticGeoIPBackendGeoLite2, GeoIPPath: geoDir,
		},
	}
	if c, r, city := w2.lookupStatGeo("1.2.3.45"); c != "China" || r != "Guangdong" || city != "Shenzhen" {
		t.Fatalf("geolite2 查询 = (%q, %q, %q)", c, r, city)
	}
	if c, r, city := w2.lookupStatGeo("192.168.1.5"); c != "" || r != "" || city != "" {
		t.Fatalf("geolite2 私网应返回空: (%q, %q, %q)", c, r, city)
	}

	// 后端关闭：不查库，返回空。
	w3 := &Website{
		Id:               8203,
		PluginStatistics: &config.PluginStatisticConfig{Open: true, GeoIPPath: xdbPath},
	}
	if c, r, city := w3.lookupStatGeo("203.0.113.45"); c != "" || r != "" || city != "" {
		t.Fatalf("后端关闭应返回空: (%q, %q, %q)", c, r, city)
	}
}

func TestStatGeoPathResolveAndReload(t *testing.T) {
	oldExec := config.ExecPath
	defer func() { config.ExecPath = oldExec }()
	config.ExecPath = "/srv/anqi/"

	if got := statGeoResolvePath("", statGeoDefaultIp2RegionPath); got != "/srv/anqi/data/ip2region.xdb" {
		t.Fatalf("默认 ip2region 路径 = %q", got)
	}
	if got := statGeoResolvePath("  ", statGeoDefaultGeoLite2Dir); got != "/srv/anqi/data/geolite2" {
		t.Fatalf("默认 geolite2 目录 = %q", got)
	}
	if got := statGeoResolvePath("data/custom.xdb", statGeoDefaultIp2RegionPath); got != "/srv/anqi/data/custom.xdb" {
		t.Fatalf("相对路径解析 = %q", got)
	}
	if got := statGeoResolvePath("/abs/path/geo", statGeoDefaultGeoLite2Dir); got != "/abs/path/geo" {
		t.Fatalf("绝对路径不应拼 ExecPath = %q", got)
	}

	// 文件变更（大小/内容变化）后缓存应重载。
	path := filepath.Join(t.TempDir(), "ip2region.xdb")
	first := []statTestXDBRegion{
		{start: statTestIP("1.2.3.0"), end: statTestIP("1.2.3.255"), region: "甲国|0|甲省|甲市|ISP"},
	}
	second := []statTestXDBRegion{
		{start: statTestIP("1.2.3.0"), end: statTestIP("1.2.3.255"), region: "乙国乙国|0|乙省乙省|乙市乙市|ISP2"},
	}
	if err := os.WriteFile(path, statTestBuildXDB(t, binary.LittleEndian, statIp2StructIPv4Only, 4, first), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &Website{
		Id:     8301,
		System: &config.SystemConfig{Timezone: "UTC"},
		PluginStatistics: &config.PluginStatisticConfig{
			Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
			GeoIPBackend: config.StatisticGeoIPBackendIp2Region, GeoIPPath: path,
		},
	}
	if c, r, city := w.lookupStatGeo("1.2.3.5"); c != "甲国" || r != "甲省" || city != "甲市" {
		t.Fatalf("首次查询 = (%q, %q, %q)", c, r, city)
	}
	// 同一路径重写（长度变大），并显式推进 modtime 以免文件系统时间粒度影响。
	if err := os.WriteFile(path, statTestBuildXDB(t, binary.LittleEndian, statIp2StructIPv4Only, 4, second), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	if c, r, city := w.lookupStatGeo("1.2.3.5"); c != "乙国乙国" || r != "乙省乙省" || city != "乙市乙市" {
		t.Fatalf("文件变更后查询 = (%q, %q, %q)", c, r, city)
	}
}

// TestBuildStatEventPopulatesGeo 验证 BuildStatEvent 在 IP 掩码前用完整 IP 查地域并写入事件。
func TestBuildStatEventPopulatesGeo(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	xdbPath := filepath.Join(t.TempDir(), "ip2region.xdb")
	if err := os.WriteFile(xdbPath, statTestBuildXDB(t, binary.LittleEndian, statIp2StructIPv4Only, 4, statTestXDBSample()), 0o600); err != nil {
		t.Fatal(err)
	}
	w := newStatTestWebsite(&config.PluginStatisticConfig{
		Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
		GeoIPBackend: config.StatisticGeoIPBackendIp2Region, GeoIPPath: xdbPath,
	})
	in := statTestInput(now)
	in.Ip = "203.0.113.45"
	got := w.BuildStatEvent(statTestEvent(now), in)
	if got == nil {
		t.Fatal("合法事件不应被丢弃")
	}
	if got.Country != "中国" || got.Region != "北京市" || got.City != "北京市" {
		t.Fatalf("geo = (%q, %q, %q), want (中国, 北京市, 北京市)", got.Country, got.Region, got.City)
	}
	// 落库 IP 仍按站点策略掩码，证明 GeoIP 查的是掩码前的完整 IP。
	if got.Ip != "203.0.113.0" {
		t.Fatalf("mask 后 ip = %q, want 203.0.113.0", got.Ip)
	}

	// 反向对照：GeoIP 关闭时同 IP 的地域为空。
	off := newStatTestWebsite(&config.PluginStatisticConfig{
		Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
	})
	gotOff := off.BuildStatEvent(statTestEvent(now), in)
	if gotOff == nil {
		t.Fatal("GeoIP 关闭不应丢弃事件")
	}
	if gotOff.Country != "" || gotOff.Region != "" || gotOff.City != "" {
		t.Fatalf("GeoIP 关闭时地域应为空: (%q, %q, %q)", gotOff.Country, gotOff.Region, gotOff.City)
	}
}

// ===== ip2region xdb 自动下载 =====

func statTestServeXDB(t *testing.T, payload []byte) (url, sha string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(payload)
	return srv.URL, hex.EncodeToString(sum[:])
}

func statTestUseDownloadServer(t *testing.T, url, sha string) {
	t.Helper()
	oldURL, oldSHA := statGeoIp2RegionDownloadURL, statGeoIp2RegionDownloadSHA256
	statGeoIp2RegionDownloadURL, statGeoIp2RegionDownloadSHA256 = url, sha
	t.Cleanup(func() {
		statGeoIp2RegionDownloadURL, statGeoIp2RegionDownloadSHA256 = oldURL, oldSHA
	})
}

func TestStatGeoIPDownloadAndLookup(t *testing.T) {
	payload := statTestBuildXDB(t, binary.LittleEndian, statIp2StructWithIP, statIp2IPv4Version, []statTestXDBRegion{
		{start: statTestIP("1.2.4.0"), end: statTestIP("1.2.4.255"), region: "中国|北京市|北京市|0|CN"},
	})
	url, sha := statTestServeXDB(t, payload)
	statTestUseDownloadServer(t, url, sha)

	target := filepath.Join(t.TempDir(), "nested", "ip2region.xdb")
	w := newStatTestWebsite(&config.PluginStatisticConfig{
		Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
		GeoIPBackend: config.StatisticGeoIPBackendIp2Region, GeoIPPath: target,
	})
	if c, r, city := w.lookupStatGeo("1.2.4.8"); c != "" || r != "" || city != "" {
		t.Fatalf("下载前应降级为空，实得 (%q, %q, %q)", c, r, city)
	}
	if st := StatGeoIPStatus(target); st.Available || st.Downloading || st.Path != target {
		t.Fatalf("下载前状态异常: %+v", st)
	}

	res, err := StatGeoIPDownload(target, false)
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	if !res.Downloaded || !res.Available || res.Size != int64(len(payload)) || res.SHA256 != sha {
		t.Fatalf("下载回执异常: %+v", res)
	}
	if st := StatGeoIPStatus(target); !st.Available || st.Version != statIp2StructWithIP {
		t.Fatalf("下载后状态异常: %+v", st)
	}
	// 文件落盘后，statGeoFileSig 变化应触发缓存重载，并正确解析新版 xdb 字段。
	if c, r, city := w.lookupStatGeo("1.2.4.8"); c != "中国" || r != "北京市" || city != "北京市" {
		t.Fatalf("下载后查询 = (%q, %q, %q)，want (中国, 北京市, 北京市)", c, r, city)
	}
	// 不强制时不覆盖已有文件。
	res2, err := StatGeoIPDownload(target, false)
	if err != nil || res2.Downloaded {
		t.Fatalf("已有文件不应重复下载: res=%+v err=%v", res2, err)
	}
	// 强制更新应重新原子替换。
	res3, err := StatGeoIPDownload(target, true)
	if err != nil || !res3.Downloaded {
		t.Fatalf("强制更新失败: res=%+v err=%v", res3, err)
	}
}

func TestStatGeoIPDownloadRejectsBadChecksum(t *testing.T) {
	payload := statTestBuildXDB(t, binary.LittleEndian, statIp2StructIPv4Only, 4, []statTestXDBRegion{
		{start: statTestIP("1.2.3.0"), end: statTestIP("1.2.3.255"), region: "中国|0|广东省|深圳市|电信"},
	})
	url, sha := statTestServeXDB(t, payload)
	// 反向对照：把期望 sha256 改坏，必须拒绝落盘；随后恢复正确值必须成功。
	statTestUseDownloadServer(t, url, sha)
	statGeoIp2RegionDownloadSHA256 = strings.Repeat("0", 64)

	dir := t.TempDir()
	target := filepath.Join(dir, "ip2region.xdb")
	if _, err := StatGeoIPDownload(target, false); err == nil {
		t.Fatal("sha256 不符应拒绝下载")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("校验失败不应留下目标文件")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("校验失败应清理临时文件，实得 %v (%v)", entries, err)
	}

	statGeoIp2RegionDownloadSHA256 = sha
	if _, err := StatGeoIPDownload(target, false); err != nil {
		t.Fatalf("恢复正确 sha256 后应下载成功: %v", err)
	}
}

func TestStatGeoAutoDownloadAsync(t *testing.T) {
	payload := statTestBuildXDB(t, binary.LittleEndian, statIp2StructWithIP, statIp2IPv4Version, []statTestXDBRegion{
		{start: statTestIP("1.2.4.0"), end: statTestIP("1.2.4.255"), region: "中国|北京市|北京市|0|CN"},
	})
	url, sha := statTestServeXDB(t, payload)
	statTestUseDownloadServer(t, url, sha)
	old := statGeoAutoDownloadOnMiss
	statGeoAutoDownloadOnMiss = true
	t.Cleanup(func() { statGeoAutoDownloadOnMiss = old })

	target := filepath.Join(t.TempDir(), "ip2region.xdb")
	w := newStatTestWebsite(&config.PluginStatisticConfig{
		Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
		GeoIPBackend: config.StatisticGeoIPBackendIp2Region, GeoIPPath: target,
	})
	if c, r, city := w.lookupStatGeo("1.2.4.8"); c != "" || r != "" || city != "" {
		t.Fatal("首次缺失应降级为空且不阻塞")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(target); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if c, r, city := w.lookupStatGeo("1.2.4.8"); c != "中国" || r != "北京市" || city != "北京市" {
		t.Fatalf("异步下载完成后应能查到地域，实得 (%q, %q, %q)", c, r, city)
	}
}
