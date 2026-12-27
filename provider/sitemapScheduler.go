package provider

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sitemap 生成调度（R-930）。
//
// 背景：sitemap 过去只有两条更新路径：
//
//	① 手动点「生成」→ 全量重建（provider/sitemap.go: BuildSitemap）；
//	② 发布新文章时增量追加一条（AddonSitemap）。
//
// 两条路都盖不住「先存草稿、后发布」：保存逻辑把已存在的草稿当成已有内容
// （newPost=false），而 SuccessReleaseArchive 只在 newPost=true 时才增量追加，
// 于是文章发布了却不在 sitemap 里 —— 用户 2026-12-27 反馈「文章发布成功了，
// 但 sitemap 里没有它；手动重建一次又出现了」。
//
// 本文件补三件事：
//
//   - 延时生成（合并）：内容变更只标脏，延时窗口内的多次变更合并成一次全量重建；
//   - 定时生成（兜底）：cron 定期重建，进程重启丢掉的脏标记也能补回来；
//   - 加锁：站点级互斥锁，同一站点同一时刻只允许一次生成在进行。
//
// 三者的分工要分清，别互相顶替：
//
//	增量追加  = 立刻可见（刚发布的 URL 马上能被爬虫抓到）；
//	延时重建  = 正确性兜底（草稿转发布、撤回发布、改名改 lastmod、删文章）；
//	定时重建  = 兜底的兜底（进程重启、脏标记丢失、增量路径自己出 bug）。
//
// 全量重建才是权威口径：它从库里现算「已发布」的全集，
// 增量追加只是在既有分片尾部接一条，两条路径都可能与真相不一致。

const (
	// sitemapRebuildDelayDefault 是「内容变更 → 合并重建」的默认延时窗口（秒）。
	//
	// 取 60 秒是权衡：一次编辑可能连着触发好几次保存，
	// 窗口太短会把一次编辑变成好几次全量重建；太长则新文章迟迟不进 sitemap。
	sitemapRebuildDelayDefault = 60
	// sitemapRebuildDelayEnv 允许运维改这个窗口。设为 0 表示关掉延时生成
	//（只保留定时生成与手动生成）。
	sitemapRebuildDelayEnv = "ANQI_SITEMAP_REBUILD_DELAY"

	// sitemapRebuildMinIntervalDefault 是两次「内容变更触发的全量重建」之间的
	// 最小间隔（秒）。
	//
	// 没有它，一次批量导入（几百篇文章）会变成几百次全量重建：
	// 合并窗口只保证「同一分钟内只重建一次」，而导入会横跨很多分钟。
	// 定时兜底会补上被跳过的那些次，所以这里跳过是安全的。
	sitemapRebuildMinIntervalDefault = 300
	// sitemapRebuildMinIntervalEnv 允许运维改这个最小间隔。
	sitemapRebuildMinIntervalEnv = "ANQI_SITEMAP_REBUILD_MIN_INTERVAL"

	// sitemapMaxAgeDefault 是定时兜底的最大间隔（秒）：
	// sitemap 超过这个时间没做过全量重建就补一次。
	sitemapMaxAgeDefault = 24 * 3600
	// sitemapMaxAgeEnv 允许运维改这个最大间隔。
	sitemapMaxAgeEnv = "ANQI_SITEMAP_MAX_AGE"
)

// sitemapRebuildTimeFile 是「上次全量重建」的时间戳文件名（放在站点缓存目录）。
//
// 不能复用 sitemap-time.log：那个文件在增量追加（AddonSitemap）时也会刷新，
// 拿它判「过期」会让只增量、不全量的站点永远不算过期 ——
// 而增量路径正是漏文章的那条路（草稿转发布），必须由全量重建兜底。
const sitemapRebuildTimeFile = "sitemap-rebuild.log"

// sitemapSchedulerState 是单个站点的调度状态。
//
// 挂在包级 map 上而不是 Website 字段：CurrentSite/CurrentSubSite 返回的是
// 请求副本（cloneWithContext 浅拷贝），字段级的标记挡不住跨请求的并发，
// 副本各自为政就会出现「A 请求标脏、B 请求看不到」的漏更新。
// 同一类问题在 llmsBuildStatuses 上已经踩过一次（见 provider/llms.go）。
type sitemapSchedulerState struct {
	mu    sync.Mutex
	timer *time.Timer
	// building 表示这个站点当前正在重建。
	building bool
	// pending 是尚未被全量重建覆盖的变更条数。
	//
	// 用计数而不是布尔：重建期间到达的变更不能被重建结束时的「清零」吞掉 ——
	// 那次重建读库的时刻早于变更到达的时刻，它根本没见过这条变更。
	pending int64
	// lastBuild 是上次全量重建成功的时间（Unix 秒）。
	lastBuild int64
	// rebuilds 是本进程内的全量重建次数（调试用）。
	rebuilds int64
	// lastErr 是上次重建的失败原因。
	lastErr error
	// action 是真正执行重建的动作。
	//
	// 抽成字段是为了让测试能换成计数函数：不碰真实文件、不碰真实库，
	// 也能验证「多次标脏只重建一次」这类调度语义。
	action func(task *Website) error
}

// sitemapSchedulers 按站点 id 保存调度状态。
var sitemapSchedulers sync.Map

// sitemapSiteLocks 按站点 id 保存生成锁。
var sitemapSiteLocks sync.Map

// sitemapSchedulerStateOf 返回（必要时创建）站点共享的调度状态。
func (w *Website) sitemapSchedulerStateOf() *sitemapSchedulerState {
	if w == nil {
		return nil
	}
	if v, ok := sitemapSchedulers.Load(w.Id); ok {
		return v.(*sitemapSchedulerState)
	}
	state := &sitemapSchedulerState{
		action: defaultSitemapRebuildAction,
	}
	actual, _ := sitemapSchedulers.LoadOrStore(w.Id, state)
	return actual.(*sitemapSchedulerState)
}

// defaultSitemapRebuildAction 是延时/定时重建的默认动作：站点全量重建。
//
// 动作接收 task（脱离请求上下文的副本）而不是闭包捕获站点：
// 捕获到的是「第一次创建状态的请求副本」，它带着那个请求的 ctx，
// 定时器触发时请求早已结束，ctx 一 cancel 查询就直接失败。
func defaultSitemapRebuildAction(task *Website) error {
	return task.buildSitemap()
}

// withSiteSitemapLock 站点级生成锁。
//
// 锁的粒度是「站点」而不是「文件」：sitemap 生成是「读 index → 改 → 写回」的
// 多文件过程，按文件加锁挡不住「一个进程写全量、另一个进程改增量」这种跨文件交错 ——
// index 里会少一条条目，对外就少一个可被抓到的地址。
//
// 为什么放包级 map 而不是 Website 字段：同 llmsBuildStatuses 的理由 ——
// 站点对象在请求里是副本，字段级锁挡不住跨请求并发。
//
// 锁的顺序恒为「站点锁 → 路径锁」（站点锁一定先于任何 withSitemapLock 拿到），
// 所以不存在加锁顺序反转导致的死锁。
func withSiteSitemapLock(siteId uint, fn func() error) error {
	value, _ := sitemapSiteLocks.LoadOrStore(siteId, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	return fn()
}

// sitemapAutoBuildEnabled 判断站点是否开启了「自动生成 Sitemap」。
//
// 后台的「Sitemap 生成方法：手动 / 自动」（config.PluginSitemapConfig.AutoBuild）
// 是站点管理员的显式配置：手动模式下内容变更与定时兜底都不该自动重建 sitemap，
// 只有管理员点「生成」（BuildSitemap）才会写入文件。
func (w *Website) sitemapAutoBuildEnabled() bool {
	return w != nil && w.PluginSitemap != nil && w.PluginSitemap.AutoBuild == 1
}

// MarkSitemapDirty 标记 sitemap 需要重建（内容变更后调用）。
//
// 只标脏不立即生成：一次编辑可能连着触发好几次保存，而全量重建不便宜，
// 真正的生成交给延时窗口合并（scheduleSitemapRebuild）。
//
// 标脏是「必要但不充分」的：定时兜底会补上被最小间隔跳过的那些次，
// 所以即使这次变更要等下一轮定时任务才落盘，也不会丢。
//
// 手动模式（AutoBuild != 1）不标脏：那段配置的语义就是「只在管理员点生成时更新」。
func (w *Website) MarkSitemapDirty() {
	if w == nil || w.Id == 0 {
		return
	}
	if !w.sitemapAutoBuildEnabled() {
		return
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return
	}
	state.mu.Lock()
	state.pending++
	state.mu.Unlock()

	w.scheduleSitemapRebuild(sitemapRebuildDelay())
}

// sitemapPendingCount 返回尚未被全量重建覆盖的变更条数。
func (w *Website) sitemapPendingCount() int64 {
	if w == nil || w.Id == 0 {
		return 0
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return 0
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.pending
}

// snapshotSitemapPending 记下当前排队的变更条数。
//
// 配合 consumeSitemapPending 使用：只有「重建开始前就排队的那些」才算被消费，
// 重建期间新到的变更必须留在队列里 —— 那次重建读库的时刻早于变更到达的时刻，
// 它根本没见过这条变更。
func (w *Website) snapshotSitemapPending() int64 {
	if w == nil || w.Id == 0 {
		return 0
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return 0
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.pending
}

// consumeSitemapPending 消费掉已被某次全量重建覆盖的变更条数。
func (w *Website) consumeSitemapPending(snapshot int64) {
	if w == nil || w.Id == 0 || snapshot <= 0 {
		return
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	state.pending -= snapshot
	if state.pending < 0 {
		state.pending = 0
	}
}

// scheduleSitemapRebuild 排一次延时合并重建。
//
// 已有待触发的定时器时不重启它：重启等于把窗口往后推，
// 持续编辑时重建会被无限推迟（每次编辑都把时间点往后挪一点，永远轮不到）。
// 已经排好的那次会在窗口到期时看到 pending 里堆积的全部变更。
func (w *Website) scheduleSitemapRebuild(delay time.Duration) {
	if w == nil || w.Id == 0 || delay <= 0 {
		return
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return
	}
	// 必须在这里就脱离请求上下文：定时器到期时请求早已结束，
	// 带着请求 ctx 的副本查询会直接报 context canceled，任务静默跑一半就没了。
	task := w.Async()

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.timer != nil {
		return
	}
	state.timer = time.AfterFunc(delay, func() {
		state.mu.Lock()
		state.timer = nil
		state.mu.Unlock()
		// 定时器回调跑在独立 goroutine 里，没有 iris 的 per-request recover 兜底：
		// 这里 panic 会打挂整个进程，必须自己 recover。
		defer func() {
			if r := recover(); r != nil {
				slog.Error("sitemap 延时重建 panic", "site_id", task.Id, "panic", r)
			}
		}()
		task.runScheduledSitemapRebuild(task)
	})
}

// runScheduledSitemapRebuild 执行延时窗口到期后的那次重建。
func (w *Website) runScheduledSitemapRebuild(task *Website) {
	state := task.sitemapSchedulerStateOf()
	if state == nil {
		return
	}
	// 管理员在排期期间把「自动生成 Sitemap」切回了手动：已排队的脏标记作废，
	// 不能拿旧排期覆盖他的新选择。
	if !task.sitemapAutoBuildEnabled() {
		task.consumeSitemapPending(task.snapshotSitemapPending())
		return
	}
	// 排队的变更可能已被手动生成（BuildSitemap）或上一轮定时重建消费掉：
	// 没有待消费的变更就不该再做一次全量重建。
	if task.sitemapPendingCount() == 0 {
		return
	}
	skipped, err := task.rebuildSitemapNow(task, false)
	if err != nil {
		slog.Error("sitemap 延时重建失败", "site_id", task.Id, "error", err)
		return
	}
	if skipped {
		// 距上次全量重建太近：变更留在队列里，等最小间隔到了再重建。
		task.scheduleSitemapRebuild(sitemapRebuildMinInterval())
		return
	}
	// 重建期间又来了变更：再排一次，别让最后那批变更等到下一轮定时任务。
	if task.sitemapPendingCount() > 0 {
		task.scheduleSitemapRebuild(sitemapRebuildDelay())
	}
}

// rebuildSitemapNow 执行一次全量重建。
//
// force=true 时忽略「最小间隔」限制（定时兜底用）：
// 定时任务本来就是来补被跳过的那些次的，再被间隔挡住就永远补不上。
//
// 返回 skipped=true 表示这次没生成（间隔太近），变更仍留在队列里。
func (w *Website) rebuildSitemapNow(task *Website, force bool) (skipped bool, err error) {
	if w == nil {
		return false, nil
	}
	if task == nil {
		task = w.Async()
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return false, nil
	}

	state.mu.Lock()
	if state.building {
		// 已经有一次重建在进行：真正的变更已经由 MarkSitemapDirty 记入 pending
		// 并排了定时器；这里不能再 pending++，否则会凭空多出一轮无变更的重建。
		state.mu.Unlock()
		return true, nil
	}
	if !force {
		last := state.lastBuild
		if last > 0 && time.Since(time.Unix(last, 0)) < sitemapRebuildMinInterval() {
			state.mu.Unlock()
			return true, nil
		}
	}
	state.building = true
	// 在途的变更：成功则被这次重建消费，失败则退回队列。
	inFlight := state.pending
	state.pending = 0
	action := state.action
	state.mu.Unlock()

	// panic 兜底：action 里的解引用（如多语言子站 System 未加载）一旦 panic，
	// 外层 recover（定时器回调 / cron goroutine）会把控制流直接带走，
	// 下面的收尾语句不会执行 —— building 卡在 true 后，该站点之后所有自动重建
	// 都会在上面那个分支静默空转（cron 的 force=true 也绕不过去），直到进程重启。
	// 所以必须在这里自己 recover 并复位状态。
	defer func() {
		if r := recover(); r != nil {
			state.mu.Lock()
			state.building = false
			state.pending += inFlight
			state.lastErr = fmt.Errorf("sitemap 重建 panic: %v", r)
			state.mu.Unlock()
			skipped = false
			err = fmt.Errorf("sitemap 重建 panic: %v", r)
		}
	}()

	if action == nil {
		action = defaultSitemapRebuildAction
	}
	err = withSiteSitemapLock(w.Id, func() error {
		return action(task)
	})

	state.mu.Lock()
	state.building = false
	if err == nil {
		state.lastBuild = time.Now().Unix()
		state.rebuilds++
		state.lastErr = nil
		// 在途的变更已被消费；重建期间新到的变更留在 pending 里（不清零）。
	} else {
		state.lastErr = err
		state.pending += inFlight
	}
	state.mu.Unlock()
	return false, err
}

// markSitemapBuilt 记录一次成功的全量重建（手动 BuildSitemap 也走这里）。
//
// 手动生成同样刷新「上次全量重建时间」：最小间隔保护与 sitemap_status
// 看到的是同一个时间点，不会出现「刚手动生成完，排队的定时器又全量跑一遍」。
func (w *Website) markSitemapBuilt() {
	if w == nil || w.Id == 0 {
		return
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return
	}
	state.mu.Lock()
	state.lastBuild = time.Now().Unix()
	state.rebuilds++
	state.lastErr = nil
	state.mu.Unlock()
}

// sitemapStale 判断 sitemap 是否太久没做全量重建。
//
// 判据是「上次全量重建时间」而不是 sitemap-time.log：后者在增量追加时也会刷新，
// 拿它判过期会让只增量的站点永远不算过期（而增量路径正是漏文章的那条路）。
func (w *Website) sitemapStale() bool {
	if w == nil {
		return false
	}
	last := w.GetSitemapRebuildTime()
	if last <= 0 {
		// 从没全量重建过：算过期。
		return true
	}
	return time.Since(time.Unix(last, 0)) > sitemapMaxAge()
}

// UpdateSitemapRebuildTime 记录「刚刚做过一次全量重建」。
func (w *Website) UpdateSitemapRebuildTime() error {
	if w == nil || w.CachePath == "" {
		return nil
	}
	path := w.CachePath + sitemapRebuildTimeFile
	return os.WriteFile(path, []byte(strconv.FormatInt(time.Now().Unix(), 10)), 0666)
}

// GetSitemapRebuildTime 返回上次全量重建的时间（Unix 秒）；没有记录时返回 0。
func (w *Website) GetSitemapRebuildTime() int64 {
	if w == nil || w.CachePath == "" {
		return 0
	}
	data, err := os.ReadFile(w.CachePath + sitemapRebuildTimeFile)
	if err != nil {
		return 0
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	return ts
}

// sitemapCronConcurrency 是定时兜底重建的最大并发站点数。
//
// 必须限流：升级后 sitemap-rebuild.log 尚不存在，所有站点在同一个 :07:01
// 同时判定过期；106 站点（AGENTS §14 的生产形态）无上限并发全量重建会同时压库。
// 取值对齐迁移闸门（默认 2）的保守量级，同类保护见 placeBatch 的 SuppressSitemap。
const sitemapCronConcurrency = 2

// SitemapCronBuild 定时重建 sitemap（兜底）。
//
// 两条触发路径：
//
//   - 脏站点：有内容变更但还没被全量重建覆盖 → 立刻重建；
//   - 过期站点：超过最大间隔没做过全量重建 → 重建。
//
// 「过期」这一条才是真正的兜底：脏标记在内存里，进程重启就没了，
// 而增量追加自己出 bug 时（文章没进 sitemap）脏标记也是空的。
//
// 只处理开了「自动生成 Sitemap」（AutoBuild==1）的站点；手动模式只能由
// 管理员点「生成」触发。并发数受 sitemapCronConcurrency 限制（见其说明）。
func SitemapCronBuild() {
	sites := make([]*Website, 0)
	for _, w := range GetWebsites() {
		if w == nil || !w.Initialed || w.DB == nil || w.System == nil {
			continue
		}
		if !w.sitemapAutoBuildEnabled() {
			continue
		}
		sites = append(sites, w)
	}
	runSitemapCronSites(sites, sitemapCronConcurrency, (*Website).cronRebuildSitemap)
}

// runSitemapCronSites 在并发上限内逐个站点执行定时重建。
//
// 单站点 panic 只记录并继续，不影响其它站点与后续轮次；
// 并发上限靠信号量，所有 goroutine 结束后才返回。
func runSitemapCronSites(sites []*Website, concurrency int, fn func(*Website)) {
	if concurrency < 1 {
		concurrency = 1
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for _, w := range sites {
		if w == nil {
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(w *Website) {
			defer wg.Done()
			defer func() { <-sem }()
			defer func() {
				if r := recover(); r != nil {
					slog.Error("sitemap 定时重建 panic", "site_id", w.Id, "panic", r)
				}
			}()
			fn(w)
		}(w)
	}
	wg.Wait()
}

// cronRebuildSitemap 是单个站点的定时兜底重建。
func (w *Website) cronRebuildSitemap() {
	if !w.sitemapAutoBuildEnabled() {
		return
	}
	pending := w.sitemapPendingCount()
	stale := w.sitemapStale()
	if pending == 0 && !stale {
		return
	}
	// force=true：定时任务就是来补被最小间隔跳过的那些次的，
	// 再被间隔挡住就永远补不上。
	if _, err := w.rebuildSitemapNow(w.Async(), true); err != nil {
		slog.Error("sitemap 定时重建失败", "site_id", w.Id, "error", err)
	}
}

// SitemapSchedulerStatus 是调度状态的对外快照（调试/运维用）。
type SitemapSchedulerStatus struct {
	// Pending 是尚未被全量重建覆盖的变更条数。
	Pending int64 `json:"pending"`
	// Rebuilding 表示当前是否正在重建。
	Rebuilding bool `json:"rebuilding"`
	// LastBuild 是上次全量重建成功的时间（Unix 秒，0 表示从没重建过）。
	LastBuild int64 `json:"last_build"`
	// Rebuilds 是本进程内的全量重建次数。
	Rebuilds int64 `json:"rebuilds"`
	// Stale 表示 sitemap 太久没做全量重建。
	Stale bool `json:"stale"`
	// LastError 是上次重建的失败原因（空表示没有）。
	LastError string `json:"last_error"`
}

// GetSitemapSchedulerStatus 返回调度状态快照。
func (w *Website) GetSitemapSchedulerStatus() *SitemapSchedulerStatus {
	if w == nil || w.Id == 0 {
		return nil
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	status := &SitemapSchedulerStatus{
		Pending:    state.pending,
		Rebuilding: state.building,
		LastBuild:  state.lastBuild,
		Rebuilds:   state.rebuilds,
	}
	if state.lastErr != nil {
		status.LastError = state.lastErr.Error()
	}
	status.Stale = w.sitemapStale()
	return status
}

// sitemapEnvSeconds 读一个以「秒」为单位的环境变量。
//
// 取值非法（非数字 / 负数）时回落到默认值并记一条告警，不报错：
// 运维手滑写错一个环境变量，不该让整站 sitemap 停止更新。
func sitemapEnvSeconds(env string, def int) int {
	raw := strings.TrimSpace(os.Getenv(env))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		slog.Warn("sitemap 环境变量取值非法，使用默认值", "env", env, "value", raw, "default", def)
		return def
	}
	return n
}

// sitemapRebuildDelay 是内容变更后的合并重建窗口。
func sitemapRebuildDelay() time.Duration {
	return time.Duration(sitemapEnvSeconds(sitemapRebuildDelayEnv, sitemapRebuildDelayDefault)) * time.Second
}

// sitemapRebuildMinInterval 是两次内容变更触发的全量重建之间的最小间隔。
func sitemapRebuildMinInterval() time.Duration {
	return time.Duration(sitemapEnvSeconds(sitemapRebuildMinIntervalEnv, sitemapRebuildMinIntervalDefault)) * time.Second
}

// sitemapMaxAge 是定时兜底重建的最大间隔。
func sitemapMaxAge() time.Duration {
	return time.Duration(sitemapEnvSeconds(sitemapMaxAgeEnv, sitemapMaxAgeDefault)) * time.Second
}
