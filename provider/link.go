package provider

import (
	"errors"
	"kandaoni.com/anqicms/library/dialect"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

func (w *Website) GetLinkList() ([]*model.Link, error) {
	var links []*model.Link
	db := w.DB.WithContext(w.Ctx())
	err := db.Order("sort asc").Find(&links).Error
	if err != nil {
		return nil, err
	}
	for _, v := range links {
		v.GetThumb(w.PluginStorage.StorageUrl)
	}

	return links, nil
}

func (w *Website) GetLinkById(id uint) (*model.Link, error) {
	var link model.Link
	if err := w.DB.Where("id = ?", id).First(&link).Error; err != nil {
		return nil, err
	}

	return &link, nil
}

func (w *Website) GetLinkByLinkAndTitle(link, title string) (*model.Link, error) {
	if link == "" {
		return nil, errors.New(w.Tr("LinkRequired"))
	}

	var friendLink model.Link
	var err error
	tx := w.DB.Where(dialect.Q(w.DB, "`link` = ?"), link)
	if title != "" {
		tx = tx.Where(dialect.Q(tx, "`title` = ?"), title)
	}
	err = tx.First(&friendLink).Error
	if err != nil {
		// 增加兼容模式查找
		if strings.HasPrefix(link, "https") {
			link = strings.ReplaceAll(link, "https://", "http://")
		} else {
			link = strings.ReplaceAll(link, "http://", "https://")
		}
		tx = w.DB.Where(dialect.Q(w.DB, "`link` = ?"), link)
		if title != "" {
			tx = tx.Where(dialect.Q(tx, "`title` = ?"), title)
		}
		err = tx.First(&friendLink).Error
	}

	if err != nil {
		return nil, err
	}

	return &friendLink, nil
}

func (w *Website) PluginLinkCheck(link *model.Link) (*model.Link, error) {
	remoteLink := link.BackLink
	if remoteLink == "" {
		remoteLink = link.Link
	}

	//获取内容
	resp, err := library.Request(remoteLink, nil)
	if err != nil {
		return nil, err
	}

	//检查内容
	htmlR := strings.NewReader(resp.Body)
	doc, err := goquery.NewDocumentFromReader(htmlR)
	if err != nil {
		return nil, err
	}

	myLink := link.MyLink
	if myLink == "" {
		myLink = w.System.BaseUrl
		if w.System.FrontUrl != "" {
			myLink = w.System.FrontUrl
		}
	}

	linkStatus := model.LinkStatusNotMatch
	//获取所有link
	aLinks := doc.Find("a")
	for i := range aLinks.Nodes {
		href, exists := aLinks.Eq(i).Attr("href")
		title := strings.TrimSpace(aLinks.Eq(i).Text())
		rel, relExists := aLinks.Eq(i).Attr("rel")
		if exists {
			if href == myLink || href == myLink+"/" {
				linkStatus = model.LinkStatusOk
				if link.MyTitle != "" && title != link.MyTitle {
					linkStatus = model.LinkStatusNotTitle
				}
				if relExists && rel == "nofollow" {
					linkStatus = model.LinkStatusNofollow
				}

				break
			}
		}
	}

	link.CheckedTime = time.Now().Unix()
	link.Status = linkStatus
	link.Save(w.DB)

	return link, nil
}
