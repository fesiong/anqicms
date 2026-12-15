package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/parnurzeal/gorequest"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/response"
)

// SitemapLimit 单个sitemap文件可包含的连接数
const PushLogFile = "push.log"

type bingData struct {
	SiteUrl string   `json:"siteUrl"`
	UrlList []string `json:"urlList"`
}

type bingData2 struct {
	Host        string   `json:"host"`
	Key         string   `json:"key"`
	KeyLocation string   `json:"keyLocation"`
	UrlList     []string `json:"urlList"`
}

func (w *Website) PushArchives(links []string) error {
	if len(links) == 0 {
		return nil
	}
	// 一次推送10个链接
	var baiduErrs []error
	var bingErrs []error
	var googleErrs []error
	for i := 0; i < len(links); i += 10 {
		end := i + 10
		if end > len(links) {
			end = len(links)
		}
		link := links[i:end]
		err1 := w.PushBaidu(link)
		if err1 != nil {
			baiduErrs = append(baiduErrs, err1)
		}
		err1 = w.PushBing(link)
		if err1 != nil {
			bingErrs = append(bingErrs, err1)
		}
		if config.GoogleValid {
			err1 = w.PushGoogle(link)
			if err1 != nil {
				googleErrs = append(googleErrs, err1)
			}
		}
	}

	if len(baiduErrs) > 0 || len(bingErrs) > 0 || len(googleErrs) > 0 {
		errMsg := ""
		if len(baiduErrs) > 1 {
			errMsg += fmt.Sprintf("Baidu: %d errors, last error: %s\n", len(baiduErrs), baiduErrs[len(baiduErrs)-1].Error())
		} else if len(baiduErrs) == 1 {
			errMsg += fmt.Sprintf("Baidu: %d Error, %s\n", len(baiduErrs), baiduErrs[0].Error())
		}
		if len(bingErrs) > 1 {
			errMsg += fmt.Sprintf("Bing: %d errors, last error: %s\n", len(bingErrs), bingErrs[len(bingErrs)-1].Error())
		} else if len(bingErrs) == 1 {
			errMsg += fmt.Sprintf("Bing: %d Error, %s\n", len(bingErrs), bingErrs[0].Error())
		}
		if len(googleErrs) > 1 {
			errMsg += fmt.Sprintf("Google: %d errors, last error: %s\n", len(googleErrs), googleErrs[len(googleErrs)-1].Error())
		} else if len(googleErrs) == 1 {
			errMsg += fmt.Sprintf("Google: %d Error, %s\n", len(googleErrs), googleErrs[0].Error())
		}

		return errors.New(errMsg)
	}

	return nil
}

func (w *Website) PushBaidu(list []string) error {
	baiduApi := w.PluginPush.BaiduApi
	if baiduApi == "" {
		return errors.New(w.Tr("BaiduActivePushIsNotConfigured"))
	}
	urlString := strings.Replace(strings.Trim(fmt.Sprint(list), "[]"), " ", "\n", -1)

	resp, err := http.Post(baiduApi, "text/plain", strings.NewReader(urlString))
	if err != nil {
		fmt.Println(err)
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	w.logPushResult("baidu", fmt.Sprintf("%v, %s", list, string(body)))
	return nil
}

func (w *Website) PushBing(list []string) error {
	bingApi := w.PluginPush.BingApi
	if bingApi == "" {
		return errors.New(w.Tr("BingActivePushIsNotConfigured"))
	}
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	// bing 推送有2种方式，一种是传统的api，另一种是 IndexNow
	if strings.HasPrefix(bingApi, "https://www.bing.com/indexnow") {
		baseUrl, err := url.Parse(frontUrl)
		if err != nil {
			return err
		}
		// IndexNow
		// 验证以下是否存在txt
		parsedUrl, err := url.Parse(bingApi)
		if err != nil {
			return err
		}
		apiKey := parsedUrl.Query().Get("key")

		txtFile := w.PublicPath + apiKey + ".txt"
		_, err = os.Stat(txtFile)
		if err != nil && os.IsNotExist(err) {
			// 生成一个
			_ = os.WriteFile(txtFile, []byte(apiKey), os.ModePerm)
		}
		// 开始推送
		postData := bingData2{
			Host:        baseUrl.Host,
			Key:         apiKey,
			KeyLocation: frontUrl + "/" + apiKey + ".txt",
			UrlList:     list,
		}
		resp, body, errs := gorequest.New().Timeout(10*time.Second).Set("Content-Type", "application/json; charset=utf-8").Post(bingApi).Send(postData).End()
		if errs != nil {
			fmt.Println(errs)
			return errs[0]
		}
		if resp.StatusCode == 200 {
			body = "URL submitted successfully"
		}
		w.logPushResult("bing", fmt.Sprintf("%v, %s", list, body))
	} else {
		postData := bingData{
			SiteUrl: frontUrl,
			UrlList: list,
		}

		_, body, errs := gorequest.New().Timeout(10*time.Second).Set("Content-Type", "application/json; charset=utf-8").Post(bingApi).Send(postData).End()
		if errs != nil {
			fmt.Println(errs)
			return errs[0]
		}
		w.logPushResult("bing", fmt.Sprintf("%v, %s", list, body))
	}

	return nil
}

func (w *Website) logPushResult(spider string, result string) {
	pushLog := response.PushLog{
		CreatedTime: time.Now().Unix(),
		Result:      result,
		Spider:      spider,
	}

	content, err := json.Marshal(pushLog)

	if err == nil {
		library.DebugLog(w.CachePath, PushLogFile, string(content))
	}
}

func (w *Website) GetLastPushList() ([]response.PushLog, error) {
	var pushLogs []response.PushLog
	//获取20条数据
	filePath := w.CachePath + PushLogFile
	logFile, err := os.Open(filePath)
	if nil != err {
		//打开失败
		return pushLogs, nil
	}
	defer logFile.Close()

	line := int64(1)
	cursor := int64(0)
	stat, err := logFile.Stat()
	fileSize := stat.Size()
	tmp := ""
	for {
		cursor -= 1
		logFile.Seek(cursor, io.SeekEnd)

		char := make([]byte, 1)
		logFile.Read(char)

		if cursor != -1 && (char[0] == 10 || char[0] == 13) {
			//跳到一个新行，清空
			line++
			//解析
			if tmp != "" {
				var pushLog response.PushLog
				err := json.Unmarshal([]byte(tmp), &pushLog)
				if err == nil {
					pushLogs = append(pushLogs, pushLog)
				}
			}
			tmp = ""
		}

		tmp = string(char) + tmp

		if cursor == -fileSize {
			// stop if we are at the beginning
			break
		}
		if line == 100 {
			break
		}
	}
	//解析最后一条
	if tmp != "" {
		var pushLog response.PushLog
		err := json.Unmarshal([]byte(tmp), &pushLog)
		if err == nil {
			pushLogs = append(pushLogs, pushLog)
		}
	}

	return pushLogs, nil
}

// GetRobots 返回站点 robots.txt 内容。
//
// 文件不存在或内容为空时返回按当前配置自动生成的默认内容，保证后台看到的就是
// 前台实际返回的（见 fileServe 的自动生成分支）。
func (w *Website) GetRobots() string {
	robotsPath := w.PublicPath + "robots.txt"
	robots, err := os.ReadFile(robotsPath)
	if err != nil || strings.TrimSpace(string(robots)) == "" {
		return BuildAutoRobots(w)
	}

	return string(robots)
}

// maxRobotsTxtBytes 是 robots.txt 的解析上限。RFC 9309 §2.2.1 要求爬虫
// 「SHOULD parse at least 500 kibibytes」，超过这个体积的部分各家实现不保证读取。
//
// 与 llms.txt 不同，这里选择「超限拒绝保存」而不是截断：robots 是逐行指令，
// 截掉尾部可能让某条 Disallow 变成半句或整条消失，等于静默改了抓取策略（G-01）。
const maxRobotsTxtBytes = 500 * 1024

// SaveRobots 保存站点自定义 robots.txt。
//
// 内容为空（或只有空白）表示恢复默认：删除本地自定义文件，让站点重新按
// 「系统设置 → 按类别拦截蜘蛛」自动生成，而不是写一个 0 字节文件把默认内容
// 永远遮住（2026-12-15 实测：清空保存后线上 robots.txt 一直是空文件）。
func (w *Website) SaveRobots(robots string) error {
	robotsPath := w.PublicPath + "robots.txt"

	if strings.TrimSpace(robots) == "" {
		if err := os.Remove(robotsPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		// 静态服务器上可能还留着旧文件，用默认内容覆盖，避免 CDN 继续吐旧规则。
		w.pushRobotsToStorage(BuildAutoRobots(w))
		return nil
	}

	if err := w.saveRobotsFile(robots, maxRobotsTxtBytes); err != nil {
		return err
	}
	// 上传到静态服务器
	_ = w.SyncHtmlCacheToStorage(robotsPath, "robots.txt")

	return nil
}

// saveRobotsFile 只负责写本地文件：原子替换 + 体积校验。
//
// 拆出来是为了让这两件事能单独测，不必构造带存储配置和 I18n 的完整站点。
func (w *Website) saveRobotsFile(robots string, limit int) error {
	robotsPath := w.PublicPath + "robots.txt"

	if len(robots) > limit {
		return fmt.Errorf("robots.txt 内容 %d 字节，超过 %d 字节上限，未写入（原文件保持不变）", len(robots), limit)
	}

	// 原实现 os.OpenFile(O_TRUNC) 直写：写一半失败会把线上 robots.txt 截成半截，
	// 而它直接决定所有爬虫的放行规则。
	return writeFileAtomic(robotsPath, []byte(robots))
}
