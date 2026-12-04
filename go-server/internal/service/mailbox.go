package service

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// ======================== 上下文信箱 ========================

// MailboxMessage 信箱消息
type MailboxMessage struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp"`
	Read      bool   `json:"read"`
}

// Mailbox 单个信箱
type Mailbox struct {
	SessionID string           `json:"sessionId"`
	CreatedAt string           `json:"createdAt"`
	Pending   []MailboxMessage `json:"pending"`
	Delivered []MailboxMessage `json:"delivered"`
}

// MailboxInfo 信箱概要
type MailboxInfo struct {
	SessionID      string `json:"sessionId"`
	CreatedAt      string `json:"createdAt"`
	PendingCount   int    `json:"pendingCount"`
	DeliveredCount int    `json:"deliveredCount"`
}

var (
	mailboxMu  sync.Mutex
	mailboxes  = map[string]*Mailbox{}
	waiters    = map[string][]chan []MailboxMessage{}
	msgCounter int
)

func generateMsgID() string {
	msgCounter++
	return fmt.Sprintf("msg_%d_%d", time.Now().UnixMilli(), msgCounter)
}

// CreateMailbox 创建信箱（已存在则复用）
func CreateMailbox(sessionID string) *Mailbox {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	if mb, ok := mailboxes[sessionID]; ok {
		return mb
	}
	mb := &Mailbox{
		SessionID: sessionID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Pending:   []MailboxMessage{},
		Delivered: []MailboxMessage{},
	}
	mailboxes[sessionID] = mb
	fmt.Printf("[Mailbox] 创建信箱: %s (当前活跃: %d)\n", sessionID, len(mailboxes))
	return mb
}

// DestroyMailbox 销毁信箱
func DestroyMailbox(sessionID string) {
	mailboxMu.Lock()
	mb, ok := mailboxes[sessionID]
	if ok {
		fmt.Printf("[Mailbox] 销毁信箱: %s (遗留 %d 条未读)\n", sessionID, len(mb.Pending))
		delete(mailboxes, sessionID)
	}
	// 唤醒所有等待者（空数组表示信箱已关闭）
	for _, ch := range waiters[sessionID] {
		select {
		case ch <- []MailboxMessage{}:
		default:
		}
	}
	delete(waiters, sessionID)
	mailboxMu.Unlock()
}

// GetMailbox 获取信箱详情
func GetMailbox(sessionID string) *Mailbox {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	if mb, ok := mailboxes[sessionID]; ok {
		cp := *mb
		return &cp
	}
	return nil
}

// ListMailboxes 列出所有活跃信箱
func ListMailboxes() []MailboxInfo {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	out := make([]MailboxInfo, 0, len(mailboxes))
	for _, mb := range mailboxes {
		out = append(out, MailboxInfo{
			SessionID:      mb.SessionID,
			CreatedAt:      mb.CreatedAt,
			PendingCount:   len(mb.Pending),
			DeliveredCount: len(mb.Delivered),
		})
	}
	return out
}

// SendToMailbox 向指定信箱投递消息
func SendToMailbox(sessionID, source, content string) bool {
	mailboxMu.Lock()
	mb, ok := mailboxes[sessionID]
	if !ok {
		mailboxMu.Unlock()
		return false
	}
	msg := MailboxMessage{
		ID: generateMsgID(), Source: source, Content: content,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	mb.Pending = append(mb.Pending, msg)
	mb.Delivered = append(mb.Delivered, msg)
	if len(mb.Delivered) > 50 {
		mb.Delivered = mb.Delivered[len(mb.Delivered)-50:]
	}
	// 唤醒等待者
	chans := waiters[sessionID]
	delete(waiters, sessionID)
	msgs := append([]MailboxMessage{}, mb.Pending...)
	mb.Pending = []MailboxMessage{}
	mailboxMu.Unlock()

	fmt.Printf("[Mailbox] 投递到 %s: source=%s, 长度=%d\n", sessionID, source, len(content))
	for _, ch := range chans {
		select {
		case ch <- msgs:
		default:
		}
	}
	return true
}

// BroadcastToAll 广播消息到所有活跃信箱，返回投递数量
func BroadcastToAll(source, content string) int {
	mailboxMu.Lock()
	ids := make([]string, 0, len(mailboxes))
	for id := range mailboxes {
		ids = append(ids, id)
	}
	mailboxMu.Unlock()

	count := 0
	for _, id := range ids {
		if SendToMailbox(id, source, content) {
			count++
		}
	}
	fmt.Printf("[Mailbox] 广播: source=%s, 投递到 %d 个信箱\n", source, count)
	return count
}

// ReadMailbox 读取并清空待处理消息
func ReadMailbox(sessionID string) []MailboxMessage {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	mb, ok := mailboxes[sessionID]
	if !ok || len(mb.Pending) == 0 {
		return []MailboxMessage{}
	}
	msgs := append([]MailboxMessage{}, mb.Pending...)
	for i := range msgs {
		msgs[i].Read = true
	}
	mb.Pending = []MailboxMessage{}
	return msgs
}

// PendingCount 待处理消息数量
func PendingCount(sessionID string) int {
	mailboxMu.Lock()
	defer mailboxMu.Unlock()
	if mb, ok := mailboxes[sessionID]; ok {
		return len(mb.Pending)
	}
	return 0
}

// WaitForMailboxContext 阻塞等待信箱消息，支持通过 context 取消。
// 停止任务时需要立即从 wait_for 返回，否则会一直阻塞到 timeout。
func WaitForMailboxContext(ctx context.Context, sessionID string, timeout time.Duration) []MailboxMessage {
	if ctx == nil {
		ctx = context.Background()
	}
	// 已有待处理消息立即返回
	if PendingCount(sessionID) > 0 {
		return ReadMailbox(sessionID)
	}

	ch := make(chan []MailboxMessage, 1)
	mailboxMu.Lock()
	waiters[sessionID] = append(waiters[sessionID], ch)
	mailboxMu.Unlock()

	removeWaiter := func() {
		mailboxMu.Lock()
		list := waiters[sessionID]
		for i, c := range list {
			if c == ch {
				waiters[sessionID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		mailboxMu.Unlock()
	}

	select {
	case msgs := <-ch:
		return msgs
	case <-ctx.Done():
		removeWaiter()
		return []MailboxMessage{}
	case <-time.After(timeout):
		removeWaiter()
		fmt.Printf("[Mailbox] 等待超时: %s (%v)\n", sessionID, timeout)
		return []MailboxMessage{}
	}
}

// WaitForMailbox 阻塞等待信箱消息，超时返回空数组
func WaitForMailbox(sessionID string, timeout time.Duration) []MailboxMessage {
	// 已有待处理消息立即返回
	if PendingCount(sessionID) > 0 {
		return ReadMailbox(sessionID)
	}

	ch := make(chan []MailboxMessage, 1)
	mailboxMu.Lock()
	waiters[sessionID] = append(waiters[sessionID], ch)
	mailboxMu.Unlock()

	select {
	case msgs := <-ch:
		return msgs
	case <-time.After(timeout):
		// 移除等待者
		mailboxMu.Lock()
		list := waiters[sessionID]
		for i, c := range list {
			if c == ch {
				waiters[sessionID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		mailboxMu.Unlock()
		fmt.Printf("[Mailbox] 等待超时: %s (%v)\n", sessionID, timeout)
		return []MailboxMessage{}
	}
}
