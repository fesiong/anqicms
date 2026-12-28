package provider

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// S-08 回归护栏：过期的邮件计划必须从内存队列出队，否则 Send() 会永远停在同一条过期计划上死循环刷库。
func TestMailServiceSendRemovesExpiredPlans(t *testing.T) {
	now := time.Now().Unix()
	var mu sync.Mutex
	canceled := map[string]int{}
	sent := []string{}
	ms := &MailService{
		MailQueue: []TinyMailplan{
			{Id: 1, Identifier: "expired-1", SendTime: now - 7200},
			{Id: 2, Identifier: "future-1", SendTime: now + 3600},
			{Id: 3, Identifier: "expired-2", SendTime: now - 4000},
		},
		cancelPlanHook: func(identifier string) error {
			mu.Lock()
			canceled[identifier]++
			mu.Unlock()
			return nil
		},
		sendPlanHook: func(plan TinyMailplan) error {
			mu.Lock()
			sent = append(sent, plan.Identifier)
			mu.Unlock()
			return nil
		},
	}

	done := make(chan struct{})
	go func() {
		ms.Send()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Send() 未在 2 秒内返回，过期计划可能仍在队列中死循环")
	}

	ms.mu.Lock()
	remaining := len(ms.MailQueue)
	ms.mu.Unlock()
	if remaining != 1 {
		t.Fatalf("Send() 后队列应只剩 1 条未来计划，实际 %d 条", remaining)
	}
	if canceled["expired-1"] != 1 || canceled["expired-2"] != 1 {
		t.Fatalf("每条过期计划应各取消一次，实际 %v", canceled)
	}
	if canceled["future-1"] != 0 {
		t.Fatalf("未来计划不应被取消：%v", canceled)
	}
	if len(sent) != 0 {
		t.Fatalf("过期计划不应被发送：%v", sent)
	}

	// 再次 Send：不应重复取消已出队的过期计划
	ms.Send()
	if canceled["expired-1"] != 1 || canceled["expired-2"] != 1 {
		t.Fatalf("重复 Send 不应再次取消过期计划：%v", canceled)
	}
}

// 取消失败时记录日志但不出队回退/不卡死。
func TestMailServiceSendExpiredCancelFailureDoesNotLoop(t *testing.T) {
	now := time.Now().Unix()
	cancelCalls := 0
	ms := &MailService{
		MailQueue: []TinyMailplan{{Id: 10, Identifier: "expired", SendTime: now - 5000}},
		cancelPlanHook: func(identifier string) error {
			cancelCalls++
			return errors.New("db down")
		},
		sendPlanHook: func(plan TinyMailplan) error {
			t.Fatal("过期计划不应发送")
			return nil
		},
	}
	done := make(chan struct{})
	go func() {
		ms.Send()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Send() 未返回")
	}
	if cancelCalls != 1 {
		t.Fatalf("取消失败后不应重试死循环，实际调用 %d 次", cancelCalls)
	}
	if len(ms.MailQueue) != 0 {
		t.Fatalf("取消失败后仍应出队，实际剩 %d 条", len(ms.MailQueue))
	}
}

// 发送失败达 3 次后出队并在锁外取消；失败不足 3 次保留在队列。
func TestMailServiceSendFailureRetryAndCancel(t *testing.T) {
	now := time.Now().Unix()
	cancelCalls := 0
	sendCalls := 0
	ms := &MailService{
		MailQueue: []TinyMailplan{{Id: 20, Identifier: "failing", SendTime: now}},
		cancelPlanHook: func(identifier string) error {
			cancelCalls++
			return nil
		},
		sendPlanHook: func(plan TinyMailplan) error {
			sendCalls++
			return errors.New("smtp error")
		},
	}
	ms.Send()
	if sendCalls != 1 || len(ms.MailQueue) != 1 || cancelCalls != 0 {
		t.Fatalf("首次失败应保留队列且不取消：send=%d queue=%d cancel=%d", sendCalls, len(ms.MailQueue), cancelCalls)
	}
	ms.Send()
	if sendCalls != 2 || len(ms.MailQueue) != 1 || cancelCalls != 0 {
		t.Fatalf("第二次失败仍应保留队列：send=%d queue=%d cancel=%d", sendCalls, len(ms.MailQueue), cancelCalls)
	}
	ms.Send()
	if sendCalls != 3 || len(ms.MailQueue) != 0 || cancelCalls != 1 {
		t.Fatalf("第三次失败应出队并取消一次：send=%d queue=%d cancel=%d", sendCalls, len(ms.MailQueue), cancelCalls)
	}
}

// 发送成功应出队。
func TestMailServiceSendSuccessRemovesFromQueue(t *testing.T) {
	now := time.Now().Unix()
	ms := &MailService{
		MailQueue: []TinyMailplan{
			{Id: 30, Identifier: "ok", SendTime: now},
			{Id: 31, Identifier: "future", SendTime: now + 600},
		},
		sendPlanHook: func(plan TinyMailplan) error { return nil },
	}
	ms.Send()
	if len(ms.MailQueue) != 1 || ms.MailQueue[0].Id != 31 {
		t.Fatalf("成功后应移除已发送计划，实际 %+v", ms.MailQueue)
	}
}
