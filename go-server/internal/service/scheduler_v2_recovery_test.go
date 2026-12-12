package service

import (
	"testing"

	"github.com/AutoX/go-server/internal/dao"
)

// TestIsDependencyCandidate_NoReverseDependency 锁定「重启后同项目任务互相依赖」的根因修复。
//
// 曾经的 bug：重启时把 running 任务也退回 waiting，于是会话里 A（原 running）和
// B（原 waiting）都变成 waiting，被同一轮 tick 并发评估；两边候选清单里只看到
// 对方，于是各写 depends_on 指向对方 → 循环依赖 → 双双卡死，直到无关任务跑完
// 依赖被清空才一起变成 running。
//
// 修复方式之一：候选只允许「排在自己前面」的等待者，依赖永远指向更早的任务，
// 因此不可能成环。这个测试把该规则固定下来。
func TestIsDependencyCandidate_NoReverseDependency(t *testing.T) {
	const self = 5 // 当前任务的 sort_order

	// 排在自己后面的等待者，绝不能成为依赖目标（否则可能与对方成环）
	if isDependencyCandidate(dao.QueueStateWaiting, 6, self) {
		t.Fatal("sort_order 更大的 waiting 任务不应成为依赖目标")
	}
	if isDependencyCandidate(dao.QueueStateWaiting, 5, self) {
		t.Fatal("sort_order 相同的 waiting 任务不应成为依赖目标")
	}
	if isDependencyCandidate(dao.QueueStateEvaluating, 9, self) {
		t.Fatal("sort_order 更大的 evaluating 任务不应成为依赖目标")
	}

	// 排在自己前面的等待者，可以成为依赖目标（正常 FIFO）
	if !isDependencyCandidate(dao.QueueStateWaiting, 1, self) {
		t.Fatal("sort_order 更小的 waiting 任务应可作为依赖目标")
	}
	if !isDependencyCandidate(dao.QueueStateEvaluating, 4, self) {
		t.Fatal("sort_order 更小的 evaluating 任务应可作为依赖目标")
	}

	// running 任务无论顺序，永远可作为依赖目标
	if !isDependencyCandidate(dao.QueueStateRunning, 100, self) {
		t.Fatal("running 任务必须永远可作为依赖目标")
	}
	if !isDependencyCandidate(dao.QueueStateRunning, 0, self) {
		t.Fatal("running 任务必须永远可作为依赖目标")
	}

	// 已结束的任务不是候选
	for _, st := range []dao.QueueState{
		dao.QueueStateDone, dao.QueueStateFailed, dao.QueueStateStopped,
	} {
		if isDependencyCandidate(st, 1, self) {
			t.Fatalf("已结束状态 %s 不应成为依赖目标", st)
		}
	}
}

// TestIsDependencyCandidate_RunningAlwaysWins 运行中的任务存在时，等待中的同项目任务
// 只会排队到它后面，绝不会反过来让运行中的任务依赖等待中的任务。
func TestIsDependencyCandidate_RunningAlwaysWins(t *testing.T) {
	// 模拟重启场景：A 是重启前 running（sort_order=1），B 是 waiting（sort_order=2）
	// 修复后 A 仍是 running，B 评估时能看到 A 且只允许依赖 A。
	const aSortOrder = 1
	const bSortOrder = 2

	// B 看 A（running）：可作为依赖目标
	if !isDependencyCandidate(dao.QueueStateRunning, aSortOrder, bSortOrder) {
		t.Fatal("B 应能依赖运行中的 A")
	}
	// 反过来：如果 A 被错误地退回 waiting，A 看 B（sort_order 更大）必须不可依赖
	if isDependencyCandidate(dao.QueueStateWaiting, bSortOrder, aSortOrder) {
		t.Fatal("A 绝不能依赖排在它后面的 B（这正是死锁成环的原因）")
	}
}
