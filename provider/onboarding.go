package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// 新手任务清单（内容模式首次安装）的步骤 key、存储 key 与展示窗口。
const (
	OnboardingStepSiteBasic     = "site_basic"
	OnboardingStepHomepageTDK   = "homepage_tdk"
	OnboardingStepFirstCategory = "first_category"
	OnboardingStepFirstArchive  = "first_archive"
	OnboardingStepNavigation    = "navigation"
	OnboardingStepBackup        = "backup"

	onboardingDismissedKeyPrefix = "onboarding_dismissed_"
	onboardingWindowSeconds      = int64(30 * 24 * 3600)
)

// onboardingNow 可在测试中替换为固定时钟。
var onboardingNow = time.Now

var onboardingStepOrder = []string{
	OnboardingStepSiteBasic,
	OnboardingStepHomepageTDK,
	OnboardingStepFirstCategory,
	OnboardingStepFirstArchive,
	OnboardingStepNavigation,
	OnboardingStepBackup,
}

var onboardingStepTargets = map[string]string{
	OnboardingStepSiteBasic:     "/setting/system",
	OnboardingStepHomepageTDK:   "/setting/tdk",
	OnboardingStepFirstCategory: "/archive/category",
	OnboardingStepFirstArchive:  "/archive/detail",
	OnboardingStepNavigation:    "/setting/nav",
	OnboardingStepBackup:        "/plugin/system/backup",
}

type onboardingDismissedState struct {
	Dismissed bool  `json:"dismissed"`
	UpdatedAt int64 `json:"updated_at"`
}

// onboardingFacts 是从站点真实数据收集到的事实。evaluateOnboarding 是纯函数，
// 便于对判定表、权限与分母口径单独做表驱动测试。
type onboardingFacts struct {
	System           *config.SystemConfig
	Index            *config.IndexConfig
	HasArticleModule bool
	HasCategory      bool
	HasArchive       bool
	HasNav           bool
	HasBackup        bool

	SuperAdmin  bool
	Permissions []string
}

func onboardingDismissedKey(adminID uint) string {
	return onboardingDismissedKeyPrefix + strconv.FormatUint(uint64(adminID), 10)
}

// onboardingCanAct 与 middleware.adminGroupAllows 保持同一判定口径：
// strings.HasPrefix(target, permission)。
func onboardingCanAct(facts *onboardingFacts, target string) bool {
	if facts == nil {
		return false
	}
	if facts.SuperAdmin {
		return true
	}
	for _, permission := range facts.Permissions {
		if strings.HasPrefix(target, permission) {
			return true
		}
	}
	return false
}

// isPlaceholderSiteName 判断站名是否仍是品牌占位名（安装/默认站点占位）。
func isPlaceholderSiteName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	brand := config.Brand()
	if n := strings.TrimSpace(brand.Name); n != "" && trimmed == n {
		return true
	}
	if n := strings.TrimSpace(brand.NameCN); n != "" && trimmed == n {
		return true
	}
	return false
}

// evaluateOnboarding 是纯判定函数：只根据事实与收起状态生成清单。
func evaluateOnboarding(facts *onboardingFacts, dismissed bool) *response.OnboardingStatus {
	status := &response.OnboardingStatus{
		Stage:     "operating",
		Dismissed: dismissed,
		Steps:     make([]response.OnboardingStep, 0, len(onboardingStepOrder)),
	}
	if facts == nil {
		facts = &onboardingFacts{}
	}
	if facts.System != nil {
		status.PreviewURL = strings.TrimSpace(facts.System.BaseUrl)
	}

	siteName := ""
	siteLogo := ""
	if facts.System != nil {
		siteName = facts.System.SiteName
		siteLogo = facts.System.SiteLogo
	}
	siteMissing := make([]string, 0, 2)
	if isPlaceholderSiteName(siteName) {
		siteMissing = append(siteMissing, "site_name")
	}
	if strings.TrimSpace(siteLogo) == "" {
		siteMissing = append(siteMissing, "site_logo")
	}

	seoTitle := ""
	seoDescription := ""
	if facts.Index != nil {
		seoTitle = facts.Index.SeoTitle
		seoDescription = facts.Index.SeoDescription
	}
	tdkMissing := make([]string, 0, 2)
	if strings.TrimSpace(seoTitle) == "" {
		tdkMissing = append(tdkMissing, "seo_title")
	}
	if strings.TrimSpace(seoDescription) == "" {
		tdkMissing = append(tdkMissing, "seo_description")
	}

	requiredTotal := 0
	requiredDone := 0
	for _, key := range onboardingStepOrder {
		step := response.OnboardingStep{
			Key:        key,
			Applicable: true,
			Target:     onboardingStepTargets[key],
			Missing:    []string{},
		}
		step.CanAct = onboardingCanAct(facts, step.Target)

		switch key {
		case OnboardingStepSiteBasic:
			step.Required = true
			step.Done = len(siteMissing) == 0
			step.Missing = siteMissing
		case OnboardingStepHomepageTDK:
			step.Required = true
			step.Done = len(tdkMissing) == 0
			step.Missing = tdkMissing
		case OnboardingStepFirstCategory:
			step.Required = true
			if !facts.HasArticleModule {
				step.Required = false
				step.Applicable = false
				step.Done = false
			} else {
				step.Done = facts.HasCategory
			}
		case OnboardingStepFirstArchive:
			step.Required = true
			if !facts.HasArticleModule {
				step.Required = false
				step.Applicable = false
				step.Done = false
			} else {
				step.Done = facts.HasArchive
			}
		case OnboardingStepNavigation:
			step.Required = true
			step.Done = facts.HasNav
		case OnboardingStepBackup:
			step.Required = false
			step.Done = facts.HasBackup
		}

		if step.Required && step.Applicable {
			requiredTotal++
			if step.Done {
				requiredDone++
			}
		}
		status.Steps = append(status.Steps, step)
	}

	status.RequiredTotal = requiredTotal
	status.RequiredDone = requiredDone
	status.Eligible = requiredDone < requiredTotal
	if status.Eligible && !dismissed {
		status.Stage = "setup"
	}
	return status
}

func (w *Website) readSettingValueStrict(key string) (string, bool, error) {
	if w == nil || w.DB == nil {
		return "", false, errors.New("database not ready")
	}
	var setting model.Setting
	err := w.DB.Where(dialect.Q(w.DB, "`key` = ?"), key).Take(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return setting.Value, true, nil
}

func (w *Website) readOnboardingDismissed(adminID uint) (bool, error) {
	raw, ok, err := w.readSettingValueStrict(onboardingDismissedKey(adminID))
	if err != nil {
		return false, err
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return false, nil
	}
	var state onboardingDismissedState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		log.Printf("onboarding: invalid dismissed setting for admin %d: %v", adminID, err)
		return false, nil
	}
	return state.Dismissed, nil
}

// SetOnboardingDismissed 按管理员持久化清单收起状态（当前站点库 settings 表）。
func (w *Website) SetOnboardingDismissed(adminID uint, dismissed bool) error {
	if w == nil || w.DB == nil {
		return errors.New("database not ready")
	}
	if adminID == 0 {
		return errors.New("invalid admin id")
	}
	state := onboardingDismissedState{
		Dismissed: dismissed,
		UpdatedAt: onboardingNow().Unix(),
	}
	return w.SaveSettingValue(onboardingDismissedKey(adminID), state)
}

// onboardingArticleModuleIDs 直接查询启用中的文章模型；不走缓存，避免刚建完分类/文档
// 返回首页时读到旧状态，也能把数据库错误暴露出来。
func (w *Website) onboardingArticleModuleIDs() ([]uint, error) {
	if w == nil || w.DB == nil {
		return nil, errors.New("database not ready")
	}
	var ids []uint
	err := w.DB.Table("modules").
		Where(dialect.Q(w.DB, "`status` = ?"), config.ContentStatusOK).
		Where(dialect.Q(w.DB, "`kind` = ?"), model.ModuleKindArticle).
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// onboardingExists 执行存在性查询（SELECT id ... LIMIT 1），不统计总行数。
func (w *Website) onboardingExists(table, where string, args ...interface{}) (bool, error) {
	if w == nil || w.DB == nil {
		return false, errors.New("database not ready")
	}
	var row struct {
		Id uint
	}
	tx := w.DB.Table(table).Select("id").Limit(1)
	if where != "" {
		tx = tx.Where(dialect.Q(w.DB, where), args...)
	}
	err := tx.Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// hasLocalBackup 只扫描本地备份目录，不调用 GetBackupList，也不列举远端 OSS。
func (w *Website) hasLocalBackup() bool {
	if w == nil || strings.TrimSpace(w.DataPath) == "" {
		return false
	}
	entries, err := os.ReadDir(filepath.Join(w.DataPath, "backup"))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("onboarding: scan local backup dir failed: %v", err)
		}
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".sql") || strings.HasSuffix(name, ".zip") || strings.HasSuffix(name, ".remark.json") {
			return true
		}
	}
	return false
}

// onboardingHasBackupFact 只读定时备份开关与本地备份目录，绝不触发远端备份列举。
func (w *Website) onboardingHasBackupFact() bool {
	if schedule := w.GetBackupSchedule(); schedule != nil && schedule.Enabled {
		return true
	}
	return w.hasLocalBackup()
}

// onboardingAdminPermissions 直接查询管理员及其分组权限。
// 管理员或分组记录不存在时按无权限处理；其他数据库错误必须返回，
// 不能静默降级成「所有步骤无权限」。
func (w *Website) onboardingAdminPermissions(adminID uint) (bool, []string, error) {
	if adminID == 0 {
		return false, nil, nil
	}
	if w == nil || w.DB == nil {
		return false, nil, errors.New("database not ready")
	}
	var admin model.Admin
	err := w.DB.Select("id", "group_id").
		Where(dialect.Q(w.DB, "`id` = ?"), adminID).
		Take(&admin).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if admin.GroupId == 1 {
		return true, nil, nil
	}
	var group model.AdminGroup
	err = w.DB.Select("id", "setting").
		Where(dialect.Q(w.DB, "`id` = ?"), admin.GroupId).
		Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if group.Id == 1 {
		return true, nil, nil
	}
	normalizeAdminGroupPermissions(&group)
	return false, group.Setting.Permissions, nil
}

func (w *Website) collectOnboardingFacts(adminID uint) (*onboardingFacts, error) {
	facts := &onboardingFacts{System: w.System, Index: w.Index}

	moduleIDs, err := w.onboardingArticleModuleIDs()
	if err != nil {
		return nil, err
	}
	facts.HasArticleModule = len(moduleIDs) > 0
	if facts.HasArticleModule {
		facts.HasCategory, err = w.onboardingExists(
			"categories",
			"`module_id` IN ? AND `type` <> ?",
			moduleIDs, config.CategoryTypePage,
		)
		if err != nil {
			return nil, err
		}
		facts.HasArchive, err = w.onboardingExists(
			"archives",
			"`module_id` IN ?",
			moduleIDs,
		)
		if err != nil {
			return nil, err
		}
	}

	facts.HasNav, err = w.onboardingExists("navs", "")
	if err != nil {
		return nil, err
	}

	if adminID == 1 {
		facts.SuperAdmin = true
	} else {
		superAdmin, permissions, err := w.onboardingAdminPermissions(adminID)
		if err != nil {
			return nil, fmt.Errorf("load onboarding admin %d: %w", adminID, err)
		}
		facts.SuperAdmin = superAdmin
		facts.Permissions = permissions
	}

	facts.HasBackup = w.onboardingHasBackupFact()
	return facts, nil
}

// GetOnboardingStatus 返回后台首页新手任务清单状态。
//
// 首屏短路顺序：商城模式 → install_time 缺失/超 30 天窗口（不查事实、不扫目录）→
// 读取收起偏好与必做事实 → 本地备份事实。任何路径都不列举远端备份。
func (w *Website) GetOnboardingStatus(adminID uint) (*response.OnboardingStatus, error) {
	empty := &response.OnboardingStatus{
		Stage: "operating",
		Steps: []response.OnboardingStep{},
		PreviewURL: func() string {
			if w != nil && w.System != nil {
				return strings.TrimSpace(w.System.BaseUrl)
			}
			return ""
		}(),
	}
	if w == nil {
		return nil, errors.New("website is nil")
	}
	if w.System != nil && w.System.ShopMode == 1 {
		return empty, nil
	}

	rawInstallTime, ok, err := w.readSettingValueStrict(InstallTimeKey)
	if err != nil {
		return nil, err
	}
	if !ok {
		return empty, nil
	}
	var installTime int64
	if err := json.Unmarshal([]byte(rawInstallTime), &installTime); err != nil || installTime <= 0 {
		return empty, nil
	}
	now := onboardingNow().Unix()
	if now >= installTime+onboardingWindowSeconds {
		return empty, nil
	}

	dismissed, err := w.readOnboardingDismissed(adminID)
	if err != nil {
		return nil, err
	}
	facts, err := w.collectOnboardingFacts(adminID)
	if err != nil {
		return nil, err
	}
	return evaluateOnboarding(facts, dismissed), nil
}
