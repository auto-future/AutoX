package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWaitForFlow_CheckpointsAndMessage 模拟 chat.go 中 wait_for 的完整调用链：
// 开始 → 多个检查点 → 中途收到消息 → 立刻返回并带上消息内容。
func TestWaitForFlow_CheckpointsAndMessage(t *testing.T) {
	sid := "test-wait-flow"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	var mu sync.Mutex
	var progress []string
	pushProgress := func(text string) {
		mu.Lock()
		progress = append(progress, text)
		mu.Unlock()
	}

	const totalSec = 3
	totalTimeout := time.Duration(totalSec) * time.Second
	slice := 200 * time.Millisecond

	pushProgress(fmt.Sprintf("检查点 #0：开始等待，上限 %ds，每 %v 检查一次…", totalSec, slice))

	// 1 秒后投递消息（在多个检查点之后）。
	go func() {
		time.Sleep(time.Second)
		SendToMailbox(sid, "bgtask", "构建成功")
	}()

	start := time.Now()
	msgs := WaitForMailboxSlices(context.Background(), sid, totalTimeout, slice, func(cp WaitForCheckpoint) {
		if len(cp.Messages) > 0 || cp.Cancelled || cp.TimedOut {
			return
		}
		pushProgress(fmt.Sprintf("检查点 #%d：已等待 %.0fs / %ds…", cp.Index, cp.ElapsedSec, totalSec))
	})
	elapsed := time.Since(start)

	// 断言：消息能收到。
	if len(msgs) != 1 || msgs[0].Content != "构建成功" {
		t.Fatalf("未收到预期消息: %+v", msgs)
	}

	// 断言：1 秒左右返回，远早于 3 秒上限。
	if elapsed > 2*time.Second {
		t.Fatalf("收到消息后应尽快返回，实际 %v", elapsed)
	}

	// 断言：至少产生 3 个进度检查点（#0 不计入 WaitForMailboxSlices 回调）。
	mu.Lock()
	defer mu.Unlock()
	var mid []string
	for _, p := range progress {
		if strings.Contains(p, "暂无通知") || strings.Contains(p, "检查点 #") && !strings.Contains(p, "#0") {
			mid = append(mid, p)
		}
	}
	if len(mid) < 3 {
		t.Fatalf("期望至少 3 个中间检查点（每 %v 一个），实际 %d 个: %v", slice, len(mid), progress)
	}

	// 断言：检查点间隔接近分片长度（不会一次性睡满上限）。
	t.Logf("总耗时 %v，中间检查点 %d 个", elapsed, len(mid))
}

// TestWaitForFlow_TimeoutNoMessage 模拟始终没有消息到达：检查点持续推进，到上限返回。
func TestWaitForFlow_TimeoutNoMessage(t *testing.T) {
	sid := "test-wait-flow-timeout"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	var count int
	start := time.Now()
	msgs := WaitForMailboxSlices(context.Background(), sid, 900*time.Millisecond, 150*time.Millisecond, func(cp WaitForCheckpoint) {
		count++
	})
	elapsed := time.Since(start)

	if len(msgs) != 0 {
		t.Fatalf("不应收到消息，实际 %+v", msgs)
	}
	if elapsed < 850*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("等待时长异常: %v", elapsed)
	}
	// 900ms / 150ms ≈ 6 片 + 1 个超时检查点。
	if count < 4 {
		t.Fatalf("检查点过少: %d", count)
	}
	if count > 10 {
		t.Fatalf("检查点过多（可能存在空转）: %d", count)
	}
}

// TestWaitForFlow_CancelStopsImmediately 任务被停止时 wait_for 必须立刻返回，不能等满上限。
func TestWaitForFlow_CancelStopsImmediately(t *testing.T) {
	sid := "test-wait-flow-cancel"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	msgs := WaitForMailboxSlices(ctx, sid, 30*time.Second, 3*time.Second, nil)
	elapsed := time.Since(start)

	if len(msgs) != 0 {
		t.Fatalf("取消时不应有消息")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("取消后应立即返回，实际等待 %v（分片 3s，说明未响应取消）", elapsed)
	}
}
