package service

import (
	"context"
	"testing"
	"time"
)

// TestSendToMailbox_KeepsPendingWithoutWaiter 没有等待者时，消息必须保留在 Pending 中，
// 否则「异步任务在调用 wait_for 之前就完成」会导致消息被永久丢弃。
func TestSendToMailbox_KeepsPendingWithoutWaiter(t *testing.T) {
	sid := "test-pending-keep"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	if !SendToMailbox(sid, "bg", "提前完成") {
		t.Fatal("发送消息失败")
	}
	if n := PendingCount(sid); n != 1 {
		t.Fatalf("无等待者时消息应保留在 Pending，实际 PendingCount=%d", n)
	}

	// 之后再来调用 wait_for，应能立刻拿到这条消息。
	start := time.Now()
	msgs := WaitForMailboxSlices(context.Background(), sid, 5*time.Second, 100*time.Millisecond, nil)
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("已有消息应立即可取，实际耗时 %v", elapsed)
	}
	if len(msgs) != 1 || msgs[0].Content != "提前完成" {
		t.Fatalf("未取到预期的消息: %+v", msgs)
	}
	if n := PendingCount(sid); n != 0 {
		t.Fatalf("消息被读取后 Pending 应清空，实际 %d", n)
	}
}

// TestSendToMailbox_ConsumedByWaiter 有等待者时，消息应被立即推送给等待者，不残留。
func TestSendToMailbox_ConsumedByWaiter(t *testing.T) {
	sid := "test-pending-consume"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	go func() {
		time.Sleep(150 * time.Millisecond)
		SendToMailbox(sid, "bg", "实时推送")
	}()

	msgs := WaitForMailboxSlices(context.Background(), sid, 3*time.Second, 100*time.Millisecond, nil)
	if len(msgs) != 1 || msgs[0].Content != "实时推送" {
		t.Fatalf("未收到实时推送的消息: %+v", msgs)
	}
	if n := PendingCount(sid); n != 0 {
		t.Fatalf("消息已被等待者消费，Pending 应为 0，实际 %d", n)
	}
}

// TestWaitForMailboxSlices_DefaultSliceShort 验证默认分片足够短（检查点足够密集）。
func TestWaitForMailboxSlices_DefaultSliceShort(t *testing.T) {
	if DefaultWaitSlice > 5*time.Second {
		t.Fatalf("默认分片过长: %v", DefaultWaitSlice)
	}
	// 传 0 时应回落到默认分片，而不是不切分。
	sid := "test-default-slice"
	DestroyMailbox(sid)
	CreateMailbox(sid)
	defer DestroyMailbox(sid)

	var cps []WaitForCheckpoint
	WaitForMailboxSlices(context.Background(), sid, 400*time.Millisecond, 0, func(cp WaitForCheckpoint) {
		cps = append(cps, cp)
	})
	if len(cps) < 2 {
		t.Fatalf("sliceTimeout=0 时应回落到默认分片并产生多个检查点，实际 %d 个", len(cps))
	}
}
