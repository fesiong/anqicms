package provider

import (
	"fmt"
	"log"
	"net/textproto"
	"os"
	"path/filepath"
	"sync"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

type TinyMailplan struct {
	Id         int64
	Identifier string
	SendTime   int64
	ErrorTimes int // 错误次数，最多重试3次
	LastError  string
}

type MailService struct {
	mu         sync.Mutex
	w          *Website
	ErrorTimes int
	MailQueue  []TinyMailplan

	// 测试替身：为空时走真实发送/取消（w.CancelMailPlan / ms.SendPlan）
	cancelPlanHook func(identifier string) error
	sendPlanHook   func(plan TinyMailplan) error
}

func (w *Website) NewMailService() *MailService {
	// 如果没有配置邮箱，则不需要启动服务
	ms := &MailService{
		w:          w,
		ErrorTimes: 0,
		MailQueue:  []TinyMailplan{},
	}

	go ms.init()

	return ms
}

func (ms *MailService) init() {
	// 启动的时候，把邮件计划加入队列
	var plans []model.MailPlan
	ms.w.DB.Where("status IN (0,3)").Find(&plans)
	for _, plan := range plans {
		ms.Add(&plan)
	}
	for {
		time.Sleep(time.Second * 5)
		ms.Send()
	}
}

func (ms *MailService) Add(plan *model.MailPlan) error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.MailQueue = append(ms.MailQueue, TinyMailplan{
		Id:         plan.Id,
		Identifier: plan.Identifier,
		SendTime:   plan.SendTime,
		ErrorTimes: 0,
	})

	return nil
}

// removeQueueAtLocked 在持锁状态下移除指定下标（带边界检查，避免并发改动队列后越界）
func (ms *MailService) removeQueueAtLocked(i int) bool {
	if i < 0 || i >= len(ms.MailQueue) {
		return false
	}
	ms.MailQueue = append(ms.MailQueue[:i], ms.MailQueue[i+1:]...)
	return true
}

// removeQueueByIdLocked 按计划 Id 移除（并发场景下下标可能已漂移）
func (ms *MailService) removeQueueByIdLocked(id int64) bool {
	for i := range ms.MailQueue {
		if ms.MailQueue[i].Id == id {
			ms.removeQueueAtLocked(i)
			return true
		}
	}
	return false
}

func (ms *MailService) cancelPlan(identifier string) error {
	if ms.cancelPlanHook != nil {
		return ms.cancelPlanHook(identifier)
	}
	return ms.w.CancelMailPlan(identifier, false)
}

func (ms *MailService) sendPlan(plan TinyMailplan) error {
	if ms.sendPlanHook != nil {
		return ms.sendPlanHook(plan)
	}
	return ms.SendPlan(plan)
}

func (ms *MailService) Send() {
	currentTime := time.Now().Unix()
	// 快照当前队列，避免在遍历期间持锁
	ms.mu.Lock()
	queue := append([]TinyMailplan(nil), ms.MailQueue...)
	ms.mu.Unlock()

	for _, plan := range queue {
		if plan.SendTime > currentTime {
			// 时间不到的，跳过
			continue
		}
		// 已经过时超过1小时的，不再下发：先出队，再在锁外取消计划
		if plan.SendTime < currentTime-3600 {
			ms.mu.Lock()
			ms.removeQueueByIdLocked(plan.Id)
			ms.mu.Unlock()
			if err := ms.cancelPlan(plan.Identifier); err != nil {
				log.Printf("cancel expired mail plan %s failed: %v", plan.Identifier, err)
			}
			continue
		}
		err := ms.sendPlan(plan)

		var cancelIdentifier string
		ms.mu.Lock()
		if err != nil {
			// 发送失败，记录错误次数
			plan.ErrorTimes++
			if plan.ErrorTimes >= 3 {
				// 错误次数超过3次，则删除计划
				ms.removeQueueByIdLocked(plan.Id)
				cancelIdentifier = plan.Identifier
			} else {
				// 错误次数小于3次，则更新计划
				for i := range ms.MailQueue {
					if ms.MailQueue[i].Id == plan.Id {
						ms.MailQueue[i] = plan
						break
					}
				}
			}
		} else {
			// 发送成功，删除计划
			ms.removeQueueByIdLocked(plan.Id)
		}
		ms.mu.Unlock()
		if cancelIdentifier != "" {
			if cErr := ms.cancelPlan(cancelIdentifier); cErr != nil {
				log.Printf("cancel failed mail plan %s failed: %v", cancelIdentifier, cErr)
			}
		}
	}
}

func (ms *MailService) SendPlan(tinyPlan TinyMailplan) error {
	var plan model.MailPlan
	err := ms.w.DB.Where("id = ?", tinyPlan.Id).First(&plan).Error
	if err != nil {
		return err
	}
	if plan.Status != 0 && plan.Status != 3 {
		return nil
	}
	var attach *library.Attachment
	if plan.AttachPath != "" {
		pdfBuf, err := os.ReadFile(ms.w.DataPath + plan.AttachPath)
		if err == nil {
			attach = &library.Attachment{
				Filename: filepath.Base(plan.AttachPath),
				Header: textproto.MIMEHeader{
					"Content-Disposition": []string{fmt.Sprintf("attachment; filename=\"%s\"", filepath.Base(plan.AttachPath))},
					"Content-Type":        []string{"application/pdf"},
				},
				Content: pdfBuf,
			}
		}
	}
	err = ms.w.SendMail(plan.Subject, plan.Content, attach, plan.Recipients...)
	if err != nil {
		plan.Status = 3
		plan.SendResult = err.Error()
		if len(plan.SendResult) > 1000 {
			plan.SendResult = plan.SendResult[:1000]
		}
	} else {
		plan.Status = 2
		plan.SendResult = "success"
	}
	ms.w.DB.Model(&plan).UpdateColumns(map[string]interface{}{
		"status":        plan.Status,
		"executed_time": time.Now().Unix(),
		"send_result":   plan.SendResult,
	})

	return err
}
