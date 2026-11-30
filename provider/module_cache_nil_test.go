package provider

import (
	"net"
	"sort"
	"strconv"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
)

// skipIfPrimaryDBUnreachable 先探测主库端口，不可达就跳过。
//
// 直接调 GetDBWebsiteInfo 是不安全的：它走 GetDefaultDB，连不上时那一层是
// `os.Exit(-1)`（provider/dao.go），测试进程会被整个干掉 —— 网络抖一下整包就红，
// 还看不出是环境问题。这里先廉价拨一次，把「环境不通」和「断言失败」分开。
func skipIfPrimaryDBUnreachable(t *testing.T) {
	t.Helper()
	cfg := config.Server.Mysql
	if cfg.Host == "" || cfg.Port == 0 {
		return // 没配主库就交给调用方原有的 Skip 路径
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Skipf("跳过：主库 %s 不可达（%v）", addr, err)
	}
	_ = conn.Close()
}

// TestGetCacheModulesNilCache 锁死「w.Cache 为 nil 时 GetCacheModules 直接 panic」。
//
// 这个形状在运行期真实存在，不是测试臆造：
//   - InitWebsite 里 DB 已赋值但迁移失败/站点被停用时走 Initialed=false 分支，
//     w.InitCache() 根本没跑，Cache 仍是 nil；
//   - CurrentSite 在注册表为空（或站点 1 还没注册）时兜底 createDefaultWebsite，
//     那个站点压根没有 Cache 字段值。
//
// Cache 是 library.Cache 接口，nil 接口调方法必定 panic，而模块列表是几乎所有内容页/
// 后台列表的必经查询。断言两条：缓存缺席时不 panic，且结果与走缓存时一致（不能为了
// 不 panic 就直接返回空，那会让页面静默丢模块）。
func TestGetCacheModulesNilCache(t *testing.T) {
	skipIfPrimaryDBUnreachable(t)
	dbSite, err := GetDBWebsiteInfo(1)
	if err != nil {
		t.Skipf("跳过：无法读取站点 1（%v）", err)
	}
	InitWebsite(dbSite)
	w := GetWebsite(1)
	if w == nil {
		t.Fatal("站点 1 未注册，本断言会失去意义")
	}
	if w.DB == nil {
		t.Skip("跳过：站点 1 没有数据库连接")
	}

	// 全局站点跨测试共享，这里先确保有缓存好采样期望值，测完按原值恢复（含原本为 nil 的情况）。
	saved := w.Cache
	if saved == nil {
		w.Cache = library.InitMemoryCache()
	}
	want := w.GetCacheModules()
	if len(want) == 0 {
		w.Cache = saved
		t.Skip("跳过：站点 1 没有启用中的模型，无法区分「走库」和「直接返回空」")
	}

	w.Cache = nil
	defer func() { w.Cache = saved }()

	got := w.GetCacheModules()
	if len(got) != len(want) {
		t.Fatalf("Cache 为 nil 时结果与有缓存时不一致：got %d 个模型，want %d 个", len(got), len(want))
	}
	wantIds := make([]uint, 0, len(want))
	gotIds := make([]uint, 0, len(got))
	for i := range want {
		wantIds = append(wantIds, want[i].Id)
	}
	for i := range got {
		gotIds = append(gotIds, got[i].Id)
	}
	sort.Slice(wantIds, func(i, j int) bool { return wantIds[i] < wantIds[j] })
	sort.Slice(gotIds, func(i, j int) bool { return gotIds[i] < gotIds[j] })
	for i := range wantIds {
		if gotIds[i] != wantIds[i] {
			t.Fatalf("Cache 为 nil 时返回的模型 id 集合不对：got %v，want %v", gotIds, wantIds)
		}
	}
}
