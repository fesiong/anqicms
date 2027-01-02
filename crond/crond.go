package crond

import (
	"log"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"
	"kandaoni.com/anqicms/provider"
)

var (
	crontabMu    sync.Mutex
	crontab      *cron.Cron
	cronLocation *time.Location
)

// aiArticlePlanRunning 防止 AiArticlePlan 重入：上一分钟的轮次还没跑完
// （几千条 doing 计划、每条一次外网请求，可能远超 60 秒），下一分钟又叠加
// 一轮，同一批 doing 计划被多轮并行重复扫描，外网流量成倍放大。
var aiArticlePlanRunning atomic.Bool

// tryEnterAiArticlePlan 返回非 nil 表示本次获得执行权，返回的 release 必须
// 在任务结束后调用；返回 nil 表示上一轮仍在执行，本次应直接跳过。
func tryEnterAiArticlePlan() func() {
	if !aiArticlePlanRunning.CompareAndSwap(false, true) {
		return nil
	}
	return func() { aiArticlePlanRunning.Store(false) }
}

func Crond() {
	// cron 在创建时捕获时区（默认 time.Local），系统设置修改时区后需要重建调度器，
	// 否则「每天 8 点」仍按旧时区触发。已有调度器且时区未变时直接返回，避免重复启动。
	loc := provider.CurrentLocation()
	crontabMu.Lock()
	defer crontabMu.Unlock()
	if crontab != nil && cronLocation == loc {
		return
	}
	if crontab != nil {
		crontab.Stop()
		crontab = nil
	}
	// 使用 WithChain + Recover 防止 panic 导致整个调度器崩溃
	crontab = cron.New(cron.WithSeconds(), cron.WithLocation(loc), cron.WithChain(cron.Recover(cron.DefaultLogger)))
	//每天执行
	crontab.AddFunc("@daily", dailyTask)
	// 每天8点执行
	crontab.AddFunc("1 1 8 * * *", daily8HourTask)
	// 每小时执行
	crontab.AddFunc("@hourly", hourlyTask)
	// 每10分钟执行
	crontab.AddFunc("1 */10 * * * *", hourly10MinuteTask)
	// 每分钟执行
	crontab.AddFunc("1 * * * * *", minutelyTask)
	// 每 30 秒扫描一次定时备份：独立 job，避免被 minutelyTask 中可能阻塞的同步任务
	// 拖过分钟窗口（窗口一旦错过，daily/weekly/monthly 规则要再等一天/一周/一月）。
	crontab.AddFunc("1,31 * * * * *", AutoBackup)
	// 每 30 秒扫描一次广告转化回传队列（独立 job，避免被慢任务挤掉窗口）。
	crontab.AddFunc("15,45 * * * * *", provider.ProcessConversionPostbacks)
	// 每小时第 7 分钟检查一次 sitemap：脏站点立即重建，超过最大间隔的站点兜底重建。
	// 独立 job，不挂在 daily/hourly 里：sitemap 重建在大站上可能很慢，
	// 挂在同一个 job 里会把后面的任务一起拖过窗口（窗口一错过就要再等一轮）。
	crontab.AddFunc("1 7 * * * *", provider.SitemapCronBuild)
	cronLocation = loc
	crontab.Start()
}

// Reload 在全局时区变化后重建调度器，让所有按时刻触发的任务跟随新时区。
func Reload() {
	Crond()
}

func Stop() {
	crontabMu.Lock()
	defer crontabMu.Unlock()
	if crontab != nil {
		crontab.Stop()
		crontab = nil
		cronLocation = nil
	}
}

func dailyTask() {
	//每天执行一次，清理很久的statistic
	cleanStatistics()
	// 每天清理一次回收站内容
	CleanArchives()
	// 每天检查VIP
	CleanUserVip()
	// 每天检查一次LLMs更新频率
	CheckLLMsUpdateFrequency()
	// 同步 brevo 数据
	SyncBrevo()
	// 每天清理一次过期积分
	expireUserIntegrals()
}

func daily8HourTask() {
	//每天检查一次收录量
	QuerySpiderInclude()
	// 每天8点下发前一天网站数据到邮箱
	SendStatisticsMail()
}

func hourlyTask() {
	// 每小时挖词
	startDigKeywords()
	// 每小时检查一次账号状态
	CheckAuthValid()
	// 取消活动
	UpdateActivities()
	// 检查购物车，订单
	CheckCartAndOrders()
	// 回查各渠道待完成的退款（PayPal PENDING / 微信 PROCESSING / Stripe pending）
	SyncPaypalRefunds()
}

func hourly10MinuteTask() {
	// 每十分钟检查一次采集
	CollectArticles()
	// 每十分钟统计一次统计数据
	calcStatistics()
}

func minutelyTask() {
	// 每分钟检查一次需要发布的文章
	PublishPlanContents()
	// 每分钟检查一次定量发布任务（R-811）
	PlacePublishTasks()
	// 每分钟提现
	CheckWithdrawToWechat()
	// 每分钟定期检查订单
	AutoCheckOrders()
	// 每分钟检查一次时间因子
	UpdateTimeFactor()
	// 每分钟检查一次 AI文章计划
	AiArticlePlan()
	// 优惠券过期
	CouponExpire()
}

// AutoBackup 按各站点配置的定时备份规则触发备份（每 30 秒独立扫描一次，分钟窗口去重）。
func AutoBackup() {
	now := time.Now()
	for _, w := range provider.GetWebsites() {
		if w == nil || !w.Initialed || w.DB == nil || w.System == nil {
			continue
		}
		if err := w.RunScheduledBackup(now); err != nil {
			log.Printf("站点 %d 定时备份调度出错：%v", w.Id, err)
		}
	}
}

func startDigKeywords() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.StartDigKeywords(false)
	}
}

func cleanStatistics() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.CleanStatistics()
	}
}

// expireUserIntegrals 按各站点配置的积分有效期清理过期积分。
// 半初始化站点（DB/PluginUser 为 nil）由 ExpireUserIntegrals 内部判空安全跳过。
func expireUserIntegrals() {
	now := time.Now().Unix()
	for _, w := range provider.GetWebsites() {
		if w == nil || !w.Initialed || w.DB == nil {
			continue
		}
		count, err := w.ExpireUserIntegrals(now)
		if err != nil {
			log.Printf("站点 %d 过期积分清理出错：%v", w.Id, err)
		}
		if count > 0 {
			log.Printf("站点 %d 已清零 %d 个用户的过期积分", w.Id, count)
		}
	}
}

func calcStatistics() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed || w.StatisticLog == nil {
			continue
		}
		w.StatisticLog.Calc(w.DB)
		if err := w.RefreshStatRollupsRecent(time.Now()); err != nil {
			log.Printf("站点 %d 事件统计汇总出错：%v", w.Id, err)
		}
	}
}

func PublishPlanContents() {
	websites := provider.GetWebsites()
	var ch = make(chan bool, 5)
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		ch <- true
		go func(w2 *provider.Website) {
			defer func() { <-ch }()
			w2.PublishPlanArchives()
		}(w)
	}
}

// PlacePublishTasks 站点级并发通道执行定量发布任务（R-811），不新起调度器。
func PlacePublishTasks() {
	websites := provider.GetWebsites()
	var ch = make(chan bool, 5)
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		ch <- true
		go func(w2 *provider.Website) {
			defer func() { <-ch }()
			w2.RunPlacePublishTasks()
		}(w)
	}
}

func CleanArchives() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.CleanArchives()
	}
}

func CollectArticles() {
	websites := provider.GetWebsites()
	var ch = make(chan struct{}, 5)
	var wg sync.WaitGroup

	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		wg.Add(2)
		go func(w2 *provider.Website) {
			defer wg.Done()
			defer func() { <-ch }()
			ch <- struct{}{}
			w2.AiGenerateArticles()
		}(w)
		go func(w2 *provider.Website) {
			defer wg.Done()
			defer func() { <-ch }()
			ch <- struct{}{}
			w2.CollectArticles()
		}(w)
	}
	wg.Wait()
	close(ch)
}

func QuerySpiderInclude() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.QuerySpiderInclude()
	}
}

func CheckWithdrawToWechat() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.CheckWithdrawToWechat()
	}
}

func CouponExpire() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.CheckCouponCodeExpire()
	}
}

func UpdateActivities() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.CheckActivities()
	}
}

func AutoCheckOrders() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.AutoCheckOrders()
	}
}

func CheckCartAndOrders() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.CheckCartAndOrders()
	}
}

func SyncPaypalRefunds() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.SyncPendingRefunds()
	}
}

func CleanUserVip() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.CleanUserVip()
	}
}

func CheckLLMsUpdateFrequency() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.CheckLLMsUpdateFrequency()
	}
}

func CheckAuthValid() {
	time.Sleep(time.Duration(rand.Intn(600)+1) * time.Second)
	defaultSite := provider.CurrentSite(nil)
	// 站点 1 迁移/连库失败时 System 为 nil（或注册表里没有站点 1），不能直接拿它发请求。
	if defaultSite == nil || !defaultSite.Initialed || defaultSite.System == nil {
		return
	}
	defaultSite.AnqiCheckLogin(false)
}

func UpdateTimeFactor() {
	websites := provider.GetWebsites()
	var ch = make(chan bool, 5)
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		ch <- true
		go func(w2 *provider.Website) {
			defer func() { <-ch }()
			w2.TryToRunTimeFactor()
		}(w)
	}
}

func AiArticlePlan() {
	websites := provider.GetWebsites()
	var runners []func()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		runner := w.SyncAiArticlePlan
		runners = append(runners, runner)
	}
	// 调度器只挂了 cron.Recover、没有 SkipIfStillRunning：上一轮没跑完时
	// 下一轮会照常并发启动，因此这里自己防重入。
	if !runAiArticlePlanOnce(runners) {
		log.Println("AiArticlePlan 上一轮仍在执行，跳过本轮")
	}
}

// runAiArticlePlanOnce 拿防重入闸门 → 派发全部站点任务并等待跑完 → 放闸门。
// 返回 false 表示上一轮仍在执行，本次被跳过。
func runAiArticlePlanOnce(runners []func()) bool {
	release := tryEnterAiArticlePlan()
	if release == nil {
		return false
	}
	defer release()
	runAiArticlePlanWorkers(runners)
	return true
}

// runAiArticlePlanWorkers 派发站点级同步任务（并发上限 5）并**等待全部跑完**。
//
// 不能只在派发循环里用带缓冲 channel 就返回：ch <- true 派发完最后一个站点
// 后函数立即返回，此时最多还有 5 个 SyncAiArticlePlan goroutine 在运行
// （单站点部署下循环只派发 1 个就返回）。防重入闸门由调用方在等待结束后才
// 释放，因此这里必须用 WaitGroup 汇聚——否则锁形同虚设，重叠轮次照常并发
// 轮询同一批 doing 计划。
func runAiArticlePlanWorkers(runners []func()) {
	var ch = make(chan bool, 5)
	var wg sync.WaitGroup
	for _, runner := range runners {
		ch <- true
		wg.Add(1)
		go func(run func()) {
			defer func() {
				<-ch
				wg.Done()
			}()
			run()
		}(runner)
	}
	wg.Wait()
}

func SendStatisticsMail() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.SendStatisticsMail()
		// P3 定时邮件报表（事件口径）：复用同一调度入口，按站点配置开关/节奏发送。
		w.SendStatisticsEventReportMail()
	}
}

func SyncBrevo() {
	websites := provider.GetWebsites()
	for _, w := range websites {
		if !w.Initialed {
			continue
		}
		w.SyncBrevo()
		w.RecoverPurchase()
	}
}
