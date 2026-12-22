package provider

import "fmt"

// GeoQuestionListFilter 是问题列表 / 导出共用的筛选条件。
type GeoQuestionListFilter struct {
	Keyword     string
	Status      *int
	IntentType  string
	FunnelStage string
	PlaceId     *uint
	BusinessId  *uint
	Locale      string
	Tag         string
	Priority    *int
	OrderBy     string
	Order       string
	Current     int
	PageSize    int
}

// GeoAnswerSampleListFilter 是样本列表 / 导出共用的筛选条件，也与看板下钻参数一致。
type GeoAnswerSampleListFilter struct {
	QuestionId          *uint
	Platform            string
	SampleMode          string
	Status              *int
	AnalysisStatus      *int
	IntentType          string
	PlaceId             *uint
	BusinessId          *uint
	Locale              string
	DateFrom            string
	DateTo              string
	Keyword             string
	HasOwnCitation      *int
	CitationObservable  *int
	BrandMentioned      *int
	RecommendationLevel *int
	AccuracyStatus      *int
	OrderBy             string
	Order               string
	Current             int
	PageSize            int
}

// GeoSourceListFilter 是信源列表的筛选条件。
type GeoSourceListFilter struct {
	Keyword       string
	SourceType    string
	PublishStatus *int
	Status        *int
	Cited         *int
	QuestionId    *uint
	Due           *int
	OrderBy       string
	Order         string
	Current       int
	PageSize      int
}

// GeoOverviewFilter 是可见度看板的筛选条件。
type GeoOverviewFilter struct {
	DateFrom       string
	DateTo         string
	Platform       string
	IntentType     string
	FunnelStage    string
	PlaceId        *uint
	BusinessId     *uint
	Locale         string
	SampleMode     string
	QuestionStatus string
}

// GEO 问题库枚举（与规格 5.2 一致）。
var GeoMonitorIntentTypes = []string{
	"brand", "product", "compare", "price", "region",
	"problem", "procurement", "reputation", "howto", "other",
}

var GeoMonitorFunnelStages = []string{
	"awareness", "consideration", "decision", "post_purchase",
}

var GeoMonitorSourceTypes = []string{
	"official", "media", "directory", "social", "industry", "own", "other",
}

func IsGeoIntentType(v string) bool {
	for _, item := range GeoMonitorIntentTypes {
		if item == v {
			return true
		}
	}
	return false
}

func IsGeoFunnelStage(v string) bool {
	for _, item := range GeoMonitorFunnelStages {
		if item == v {
			return true
		}
	}
	return false
}

func IsGeoSourceType(v string) bool {
	for _, item := range GeoMonitorSourceTypes {
		if item == v {
			return true
		}
	}
	return false
}

// GeoDuplicateError 表示唯一键冲突（问题作用域 / 信源 URL / 样本 external_key）。
// DuplicateId 为已存在的记录 ID，controller 会把它放进响应的 data.duplicate_id。
type GeoDuplicateError struct {
	Object      string
	DuplicateId uint
}

func (e *GeoDuplicateError) Error() string {
	if e == nil {
		return ""
	}
	name := e.Object
	if name == "" {
		name = "记录"
	}
	return fmt.Sprintf("%s已存在，已有记录 ID：%d", name, e.DuplicateId)
}
