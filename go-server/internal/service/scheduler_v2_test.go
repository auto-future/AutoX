package service

import (
	"testing"
)

// TestMailboxIDFor_TaskScoped 锁定 v2 的核心不变量：
// 信箱键必须按任务（messageID）隔离，绝不能用 sessionID 兜底。
//
// 这条不变量一旦被破坏，就会出现「发送多个任务后 messageId 匹配错误」：
// 同一会话内多个任务共享信箱，A 的 wait_for 抢走 B 的补充输入。
func TestMailboxIDFor_TaskScoped(t *testing.T) {
	const sid = "session-abc"

	k1 := mailboxIDFor(101, sid)
	k2 := mailboxIDFor(102, sid)

	if k1 == k2 {
		t.Fatalf("不同 messageID 必须得到不同信箱键，实际相同: %q", k1)
	}
	if k1 != MessageTaskKey(101) {
		t.Fatalf("有 messageID 时必须使用 MessageTaskKey，实际 %q", k1)
	}
	if k1 == sid || k2 == sid {
		t.Fatalf("信箱键绝不能用 sessionID，实际 k1=%q", k1)
	}

	// 没有 messageID 的临时任务：也必须彼此隔离、且不等于 sessionID
	e1 := mailboxIDFor(0, sid)
	e2 := mailboxIDFor(0, sid)
	if e1 == e2 {
		t.Fatalf("临时任务信箱键必须唯一，实际相同: %q", e1)
	}
	if e1 == sid {
		t.Fatalf("临时任务信箱键不能是 sessionID")
	}
}

// TestTaskMailboxIsolation 两个任务的信箱互不串扰。
func TestTaskMailboxIsolation(t *testing.T) {
	const sid = "session-iso"
	kA := RegisterTaskMailbox(MessageTaskKey(1001), sid)
	kB := RegisterTaskMailbox(MessageTaskKey(1002), sid)
	defer ReleaseTaskMailbox(kA)
	defer ReleaseTaskMailbox(kB)

	if kA == kB {
		t.Fatalf("两个任务的信箱键不能相同")
	}

	if !DeliverToTask(kA, "manual", "给 A 的补充") {
		t.Fatal("投递到 A 失败")
	}

	// B 不应拿到 A 的消息
	if got := DrainTaskMailbox(kB); len(got) != 0 {
		t.Fatalf("B 不应收到 A 的消息，实际收到 %d 条", len(got))
	}

	got := DrainTaskMailbox(kA)
	if len(got) != 1 || got[0].Content != "给 A 的补充" {
		t.Fatalf("A 应收到自己的消息，实际 %+v", got)
	}

	// 取走后必须为空（take-once 语义）
	if again := DrainTaskMailbox(kA); len(again) != 0 {
		t.Fatalf("消息应被消费一次，第二次不应再拿到，实际 %d 条", len(again))
	}
}

// TestLabelOf 标签生成稳定且唯一（LLM 只返回标签，服务端映射回 ID）。
func TestLabelOf(t *testing.T) {
	want := []string{"A", "B", "C", "Z", "AA", "AB"}
	idx := []int{0, 1, 2, 25, 26, 27}
	for i, w := range want {
		if got := labelOf(idx[i]); got != w {
			t.Fatalf("labelOf(%d)=%q, want %q", idx[i], got, w)
		}
	}
	if labelOf(-1) != "" {
		t.Fatal("labelOf(-1) 应为空")
	}
}

// TestCleanJSONBlock 模型可能带 markdown 围栏，必须能剥掉。
func TestCleanJSONBlock(t *testing.T) {
	cases := []string{
		"```json\n{\"wait\":\"A\"}\n```",
		"```\n{\"wait\":\"A\"}\n```",
		"  {\"wait\":\"A\"}  ",
	}
	for _, c := range cases {
		if got := cleanJSONBlock(c); got != `{"wait":"A"}` {
			t.Fatalf("cleanJSONBlock(%q)=%q", c, got)
		}
	}
}
