package service

import (
	"context"
	"testing"
	"time"
)

// TestWaitForMailboxSlices_ImmediateMessages 已有待处理消息时立即返回，不做任何等待。
func TestWaitForMailboxSlices_ImmediateMessages(t *testing.T) {
	sid := "test-slice-immediate"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	if !SendToMailbox(sid, "test", "hello") {
		t.Fatal("发送消息失败")
	}

	start := time.Now()
	calls := 0
	msgs := WaitForMailboxSlices(context.Background(), sid, time.Second, 100*time.Millisecond, func(cp WaitForCheckpoint) {
		calls++
	})
	elapsed := time.Since(start)

	if len(msgs) != 1 {
		t.Fatalf("期望收到 1 条消息，实际 %d 条", len(msgs))
	}
	if elapsed > 100*time.Millisecond {
		t.Fatalf("已有消息应立即返回，实际耗时 %v", elapsed)
	}
	if calls != 1 {
		t.Fatalf("期望 1 次检查点回调，实际 %d 次", calls)
	}
}

// TestWaitForMailboxSlices_ReceiveDuringWait 等待期间收到消息应立即返回。
func TestWaitForMailboxSlices_ReceiveDuringWait(t *testing.T) {
	sid := "test-slice-receive"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	go func() {
		time.Sleep(250 * time.Millisecond)
		SendToMailbox(sid, "bg", "任务完成")
	}()

	var lastCP WaitForCheckpoint
	start := time.Now()
	msgs := WaitForMailboxSlices(context.Background(), sid, 5*time.Second, 100*time.Millisecond, func(cp WaitForCheckpoint) {
		if len(cp.Messages) > 0 {
			lastCP = cp
		}
	})
	elapsed := time.Since(start)

	if len(msgs) != 1 {
		t.Fatalf("期望收到 1 条消息，实际 %d 条", len(msgs))
	}
	if elapsed > time.Second {
		t.Fatalf("收到消息后应立即返回，实际耗时 %v", elapsed)
	}
	if len(lastCP.Messages) != 1 {
		t.Fatal("收到消息的检查点未带上 Messages")
	}
	if lastCP.Cancelled || lastCP.TimedOut {
		t.Fatal("收到消息的检查点不应标记为取消或超时")
	}
}

// TestWaitForMailboxSlices_Cancel ctx 取消后应立即返回并标记 Cancelled。
func TestWaitForMailboxSlices_Cancel(t *testing.T) {
	sid := "test-slice-cancel"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()

	var lastCP WaitForCheckpoint
	start := time.Now()
	msgs := WaitForMailboxSlices(ctx, sid, 5*time.Second, 100*time.Millisecond, func(cp WaitForCheckpoint) {
		if cp.Cancelled {
			lastCP = cp
		}
	})
	elapsed := time.Since(start)

	if len(msgs) != 0 {
		t.Fatalf("取消时不应有消息，实际 %d 条", len(msgs))
	}
	if elapsed > time.Second {
		t.Fatalf("取消后应立即返回，实际耗时 %v", elapsed)
	}
	if !lastCP.Cancelled {
		t.Fatal("检查点未标记 Cancelled")
	}
}

// TestWaitForMailboxSlices_Timeout 到达累计上限后返回空，并标记 TimedOut。
func TestWaitForMailboxSlices_Timeout(t *testing.T) {
	sid := "test-slice-timeout"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	var cps []WaitForCheckpoint
	start := time.Now()
	msgs := WaitForMailboxSlices(context.Background(), sid, 600*time.Millisecond, 150*time.Millisecond, func(cp WaitForCheckpoint) {
		cps = append(cps, cp)
	})
	elapsed := time.Since(start)

	if len(msgs) != 0 {
		t.Fatalf("超时不应有消息，实际 %d 条", len(msgs))
	}
	if elapsed < 550*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("超时时长异常: %v", elapsed)
	}
	if len(cps) < 2 {
		t.Fatalf("期望至少 2 个检查点，实际 %d 个", len(cps))
	}
	last := cps[len(cps)-1]
	if !last.TimedOut {
		t.Fatal("最后一个检查点未标记 TimedOut")
	}
	if last.ElapsedSec < 0.5 {
		t.Fatalf("累计等待时长异常: %v", last.ElapsedSec)
	}
}

// TestWaitForMailboxSlices_CheckpointIncreasing 检查点序号必须严格递增。
func TestWaitForMailboxSlices_CheckpointIncreasing(t *testing.T) {
	sid := "test-slice-index"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	var cps []WaitForCheckpoint
	WaitForMailboxSlices(context.Background(), sid, 400*time.Millisecond, 100*time.Millisecond, func(cp WaitForCheckpoint) {
		cps = append(cps, cp)
	})

	if len(cps) < 2 {
		t.Fatalf("期望多个检查点，实际 %d 个", len(cps))
	}
	prev := 0
	for _, cp := range cps {
		if cp.Index <= prev {
			t.Fatalf("检查点序号未递增: prev=%d, cur=%d", prev, cp.Index)
		}
		prev = cp.Index
	}
}

// TestWaitStrategyConstants 校验等待策略常量符合「尽量短」的预期。
func TestWaitStrategyConstants(t *testing.T) {
	if DefaultWaitSlice > 5*time.Second {
		t.Fatalf("单片等待过长: %v", DefaultWaitSlice)
	}
	if DefaultWaitTotal > 15*time.Second {
		t.Fatalf("默认累计等待过长: %v", DefaultWaitTotal)
	}
	if MaxWaitTotal > 30*time.Second {
		t.Fatalf("最大累计等待过长: %v", MaxWaitTotal)
	}
	if MinWaitTotal <= 0 {
		t.Fatal("最小累计等待必须为正")
	}
}
