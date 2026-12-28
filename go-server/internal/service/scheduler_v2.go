// Package service —— 多任务队列调度器 v2。
//
// ========================= v1 的问题（背景） =========================
//
// v1 的调度实现（旧的 queue_monitor.go + task_manager.go 中的 Submit/evaluate/
// startDependentTasks 依赖链）已从代码库移除，下面仅留作设计背景。
// v1 在一次会话中存在多个任务时，会出现「发送多个任务后 messageId 匹配错误」，根因有四条：
//
//  1. 信箱按 session 共享（见 mailbox_v2.go 注释），消息被错误的任务消费。
//  2. 依赖 ID 由 LLM 直接“编造”数字（EvalResult.RunningMessage）。模型一旦
//     返回不存在或不匹配的 ID，依赖关系就错位，任务永远等不到解锁，或者
//     本来该串行的两个同项目任务并行跑、互相踩文件。
//  3. 500ms ticker 的扫描与 executeQueueItem 里的 goroutine 会并发，同一个
//     messageID 可能被 ChatStream 执行两次。
//  4. 完成/失败/停止三处状态写入分散，顺序不稳定（done 被 running 覆盖）。
//
// ============================ v2 的做法 ============================
//
//   - **任务标识唯一**：任务 = 用户消息 ID（int64），信箱键 = "msg:<id>"。
//   - **执行互斥**：inflight 集合保证同一 messageID 同时最多一个 goroutine。
//   - **评估零幻觉**：候选任务带标签（A/B/C…），LLM 只允许返回标签；
//     服务端把标签映射回真实 messageID，返回非法标签一律视为“无依赖”。
//   - **FIFO 依赖链**：同项目时依赖“该项目未结束链的链尾”，避免多个新任务
//     同时挂在同一个运行中任务上而全部并行启动。
//   - **单一状态写入点**：所有状态变更都经 setState()，只写数据库。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 全局调度器 ========================

// taskSchedulerV2 多任务队列调度器（单例）。
type taskSchedulerV2 struct {
	mu       sync.Mutex
	inflight map[int64]struct{} // 正在被本调度器执行的 messageID

	// evalMu 串行化“评估 + 依赖决策”这一段临界区。
	// 必须串行，否则同一轮扫描里的多个同项目任务会并发评估、在候选清单里
	// 只看到彼此，被判定为“互相依赖”，回写 waiting 后形成循环依赖死锁。
	evalMu sync.Mutex

	running bool
	ctx     context.Context
	cancel  context.CancelFunc
	// lastCleanup 上次执行过期任务清理的时间（用于限制清理频率）
	lastCleanup time.Time
}

var schedulerV2 = &taskSchedulerV2{
	inflight: make(map[int64]struct{}),
}

// tickIntervalV2 扫描间隔。500ms 足够及时，且单次扫描成本低。
const tickIntervalV2 = 500 * time.Millisecond

// evalTimeoutV2 单次 LLM 评估超时。
const evalTimeoutV2 = 30 * time.Second
// taskCleanupInterval 过期任务清理的扫描间隔（避免每 tick 都遍历 map）。
const taskCleanupInterval = 2 * time.Minute

// taskCleanupMaxAge 任务结束（done/failed/stopped）后保留在内存中的最大时长，
// 超过即从 tasks map 删除，防止任务完成越多内存占用越大的 OOM。
const taskCleanupMaxAge = 2 * time.Minute

// ======================== 启停 ========================

// StartTaskSchedulerV2 启动 v2 调度器。重复调用安全。
func StartTaskSchedulerV2() {
	schedulerV2.mu.Lock()
	if schedulerV2.running {
		schedulerV2.mu.Unlock()
		return
	}
	schedulerV2.running = true
	schedulerV2.ctx, schedulerV2.cancel = context.WithCancel(context.Background())
	ctx := schedulerV2.ctx
	schedulerV2.mu.Unlock()

	// 恢复上次残留状态，返回需要“继续执行”的 running 队列项。
	// running 项不会被退回 waiting，否则重启后它会和等待中的同项目任务
	// 一起重新评估、互相依赖而双双卡死（详见 prepareRecoveryV2 注释）。
	toResume := prepareRecoveryV2()

	go func() {
		log.Printf("[SchedulerV2] 调度器已启动（tick=%v）", tickIntervalV2)

		// 先把上次未完成的 running 任务重新拉起：不重新评估，直接续跑。
		for _, it := range toResume {
			if schedulerV2.tryAcquire(it.MessageID) {
				go schedulerV2.resumeItem(it)
			}
		}

		ticker := time.NewTicker(tickIntervalV2)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				log.Printf("[SchedulerV2] 调度器已停止")
				return
			case <-ticker.C:
				schedulerV2.safeTick()
			}
		}
	}()
}

// StopTaskSchedulerV2 停止 v2 调度器。
func StopTaskSchedulerV2() {
	schedulerV2.mu.Lock()
	defer schedulerV2.mu.Unlock()
	if !schedulerV2.running {
		return
	}
	schedulerV2.running = false
	if schedulerV2.cancel != nil {
		schedulerV2.cancel()
		schedulerV2.cancel = nil
	}
}

// safeTick 保护 panic，避免一次异常让整个调度器退出。
func (s *taskSchedulerV2) safeTick() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[SchedulerV2] tick panic 已恢复: %v", r)
		}
	}()
	s.tick()
}

// prepareRecoveryV2 处理重启残留的队列状态，返回需要“继续执行”的 running 项。
//
// 关键修复（重启互踩 bug）：
//
//   - evaluating 项：它本来就没在真正执行，退回 waiting 重新评估是安全的。
//   - running 项：**绝不能退回 waiting**。若把它退回 waiting，重启后它会和
//     同项目的、原本就在等待中的任务一起进入 waiting 列表，被同一轮 tick
//     并发评估；两个任务在候选里只看到彼此，会被判成“互相依赖”，
//     写回 waiting 后形成循环依赖，直到会话里无关任务跑完依赖被清空才一起
//     变成 running —— 这正是“重启后两个任务一起卡住、又一起运行”的成因。
//
// 正确做法：running 项保持 running 状态原样续跑（不重新评估），这样
// 等待中的同项目任务在评估时能看到一个真实存在的 running 任务，按确定性
// 规则排到它后面即可，不会再出现反向依赖。
func prepareRecoveryV2() []dao.MessageQueueItem {
	// evaluating → waiting（可安全重新评估）
	if items, err := dao.ListQueueItemsByState(dao.QueueStateEvaluating); err != nil {
		log.Printf("[SchedulerV2] 恢复 evaluating 队列失败: %v", err)
	} else {
		for _, item := range items {
			log.Printf("[SchedulerV2] 恢复残留 evaluating 队列项 messageID=%d → waiting", item.MessageID)
			_ = dao.UpdateMessageState(item.MessageID, dao.QueueStateWaiting)
		}
	}

	// running → 保持 running，收集起来稍后续跑
	running, err := dao.ListQueueItemsByState(dao.QueueStateRunning)
	if err != nil {
		log.Printf("[SchedulerV2] 恢复 running 队列失败: %v", err)
		return nil
	}
	for _, item := range running {
		log.Printf("[SchedulerV2] 发现重启前运行中的任务 messageID=%d，保持 running 并续跑（不重新评估）", item.MessageID)
	}
	return running
}

// ======================== 主循环 ========================

// tick 扫描一次 waiting 队列并调度可执行任务。
func (s *taskSchedulerV2) tick() {
	// 周期性清理过期任务，防止 tasks map 无限增长造成 OOM（主因修复）
	s.cleanupTasks()
	// 1) 先按数据库真实状态解除已经结束的依赖（防止 ID 残留导致永久等待）
	if n, err := dao.ResolveResolvedDependencies(); err != nil {
		log.Printf("[SchedulerV2] 清理已结束依赖失败: %v", err)
	} else if n > 0 {
		log.Printf("[SchedulerV2] 按消息状态解除 %d 个失效依赖", n)
	}

	// 2) 取所有 waiting 队列项
	items, err := dao.ListQueueItemsByState(dao.QueueStateWaiting)
	if err != nil {
		log.Printf("[SchedulerV2] 查询 waiting 队列失败: %v", err)
		return
	}
	if len(items) == 0 {
		return
	}

	// 3) 按 sort_order 稳定排序（DB 已排序，这里再兜一次以保证 FIFO）
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SortOrder != items[j].SortOrder {
			return items[i].SortOrder < items[j].SortOrder
		}
		return items[i].ID < items[j].ID
	})

	for _, item := range items {
		if s.isInflight(item.MessageID) {
			continue // 已有 goroutine 在处理，绝不重复执行
		}
		if !s.tryAcquire(item.MessageID) {
			continue
		}
		go s.runItem(item)
	}
}
// cleanupTasks 周期性清理已完成且超过保留时长的任务，防止 tasks map 无限增长造成 OOM。
func (s *taskSchedulerV2) cleanupTasks() {
	s.mu.Lock()
	if time.Since(s.lastCleanup) < taskCleanupInterval {
		s.mu.Unlock()
		return
	}
	s.lastCleanup = time.Now()
	s.mu.Unlock()

	count := GetTaskManager().CleanupOldTasks(taskCleanupMaxAge)
	if count > 0 {
		log.Printf("[SchedulerV2] 已清理 %d 个过期任务（剩余任务数 %d）", count, len(GetTaskManager().GetAllTasks(0)))
	}
}

// isInflight / tryAcquire / release 组成执行互斥集。
func (s *taskSchedulerV2) isInflight(messageID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.inflight[messageID]
	return ok
}

func (s *taskSchedulerV2) tryAcquire(messageID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.inflight[messageID]; ok {
		return false
	}
	s.inflight[messageID] = struct{}{}
	return true
}

func (s *taskSchedulerV2) release(messageID int64) {
	s.mu.Lock()
	delete(s.inflight, messageID)
	s.mu.Unlock()
}

// ======================== 单个队列项处理 ========================

// runItem 处理一个 waiting 队列项：评估 → 排队或执行。
func (s *taskSchedulerV2) runItem(item dao.MessageQueueItem) {
	defer s.release(item.MessageID)

	// 依赖未解除则跳过（下一 tick 再试，避免无谓的 LLM 评估）
	if item.DependsOn > 0 && !s.dependencySatisfied(item.DependsOn) {
		return
	}

	userInput, err := dao.GetMessageContent(item.MessageID)
	if err != nil {
		log.Printf("[SchedulerV2] 读取消息内容失败 messageID=%d: %v", item.MessageID, err)
		s.fail(item, "读取消息内容失败: "+err.Error())
		return
	}
	if strings.TrimSpace(userInput) == "" {
		s.fail(item, "用户输入为空")
		return
	}

	// ===== 临界区：评估 + 依赖决策必须串行 =====
	// 同一轮 tick 里可能有多个同项目的 waiting 任务，如果并发评估，它们各自
	// 只能看到对方（对方还没被置 running），会互相判定“要等对方”，回写 waiting
	// 后形成循环依赖死锁 —— 这就是“重启后两个同项目任务一起卡住”的直接成因。
	// 串行后，先评估的任务若可执行会立即置 running 并落库，后评估的任务就能
	// 通过确定性规则看到它、排到它后面。
	s.evalMu.Lock()
	state, depID, evalText, project, remark := s.evaluate(item, userInput)

	if depID > 0 {
		// 排队：写依赖、回 waiting，下一轮由依赖解除后重新进入
		err := dao.UpdateQueueItemDependsEval(item.MessageID, dao.QueueStateWaiting, depID, evalText)
		s.evalMu.Unlock()
		if err != nil {
			log.Printf("[SchedulerV2] 写入依赖失败 messageID=%d: %v", item.MessageID, err)
			s.fail(item, "写入依赖失败: "+err.Error())
			return
		}
		PushQueueEvent(item.UserID, QueueEvent{
			Type:       "queue_item_queued",
			QueueID:    item.ID,
			MessageID:  item.MessageID,
			DependsOn:  depID,
			Evaluation: evalText,
			Project:    project,
			Remark:     remark,
		})
		log.Printf("[SchedulerV2] 任务 %d 排队，等待依赖 %d", item.MessageID, depID)
		return
	}

	// 无需排队：登记任务、置 running（全程持锁，保证后评估者必能看见）
	GetTaskManager().SubmitWithoutEval(item.MessageID, item.UserID, userInput, project, remark)
	if state != "" {
		GetTaskManager().SetTaskEvaluation(item.MessageID, evalText)
	}
	err = dao.UpdateMessageState(item.MessageID, dao.QueueStateRunning)
	s.evalMu.Unlock()
	if err != nil {
		log.Printf("[SchedulerV2] 置 running 失败 messageID=%d: %v", item.MessageID, err)
		s.fail(item, "置 running 失败: "+err.Error())
		return
	}
	PushQueueEvent(item.UserID, QueueEvent{
		Type:       "queue_item_running",
		QueueID:    item.ID,
		MessageID:  item.MessageID,
		Evaluation: evalText,
		Project:    project,
		Remark:     remark,
	})

	s.execute(item, userInput)
}

// resumeItem 重启后续跑一个原本处于 running 的任务。
//
// 与 runItem 的区别：**不重新评估**，直接按原 running 状态续跑。
// 这是修复“重启后误把运行中任务退回 waiting、再和同项目等待任务互相依赖”的关键：
// 运行中的任务重启后依然是运行中，等待中的同项目任务评估时能看到它，
// 从而只会老老实实排在它后面。
func (s *taskSchedulerV2) resumeItem(item dao.MessageQueueItem) {
	defer s.release(item.MessageID)

	userInput, err := dao.GetMessageContent(item.MessageID)
	if err != nil {
		log.Printf("[SchedulerV2] 续跑读取消息内容失败 messageID=%d: %v", item.MessageID, err)
		s.fail(item, "读取消息内容失败: "+err.Error())
		return
	}
	if strings.TrimSpace(userInput) == "" {
		s.fail(item, "用户输入为空")
		return
	}

	project, remark := TaskProjectRemark(item.MessageID)
	if project == "" {
		project = inferProjectFromText(userInput)
	}
	if remark == "" {
		remark = summarizeRemark(userInput)
	}

	GetTaskManager().SubmitWithoutEval(item.MessageID, item.UserID, userInput, project, remark)

	// 状态本就保持 running，这里广播一次让前端 UI 对齐（SSE 断开重连后也能纠正）。
	PushQueueEvent(item.UserID, QueueEvent{
		Type:       "queue_item_running",
		QueueID:    item.ID,
		MessageID:  item.MessageID,
		Evaluation: item.Evaluation,
		Project:    project,
		Remark:     remark,
	})
	log.Printf("[SchedulerV2] 任务 %d 续跑中（重启恢复，未重新评估）", item.MessageID)

	s.execute(item, userInput)
}

// execute 调用 ChatStream 真正执行任务，并等待其结束。
//
// 关键点：这里**同步消费事件流直到通道关闭**，确保任务真正结束时才写终态；
// v1 在 goroutine 里 for range 事件流，容易出现 done 被后续写入覆盖的竞态。
func (s *taskSchedulerV2) execute(item dao.MessageQueueItem, userInput string) {
	ctx := context.Background()
	if s.ctx != nil {
		ctx = s.ctx
	}

	// 关键修复：还原队列附件（图片/文件）一并交给 ChatStream。
	// 否则 ChatParams.Attachments 为空，buildMessages 不会把图片转成 image_url，
	// 模型就完全看不到用户发送的图片（表现为「发送图片后不读图」）。
	attachments := LoadQueueAttachments(item.UserID, item.Attachment)
	if len(attachments) > 0 {
		log.Printf("[SchedulerV2] 任务 %d 还原附件 %d 个（图片将作为多模态输入）", item.MessageID, len(attachments))
	}

	params := ChatParams{
		Messages:    []ChatMessage{{Role: "user", Content: userInput}},
		Attachments: attachments,
		UserID:   item.UserID,
		MessageID:   item.MessageID,
		UseMCP:      true,
	}

	done := make(chan error, 1)
	go func() {
		result, err := ChatStream(ctx, params)
		if err != nil {
			done <- err
			return
		}
		// 同步排空事件流，直到 ChatStream 内部关闭通道。
		for range result.Events {
		}
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			s.fail(item, err.Error())
			return
		}
		// 正常结束。ChatStream 内部会调用 CompleteTask，这里只补队列终态。
		if err := dao.UpdateMessageState(item.MessageID, dao.QueueStateDone); err != nil {
			log.Printf("[SchedulerV2] 置 done 失败 messageID=%d: %v", item.MessageID, err)
		}
		PushQueueEvent(item.UserID, QueueEvent{
			Type:      "queue_item_done",
			QueueID:   item.ID,
			MessageID: item.MessageID,
		})
		log.Printf("[SchedulerV2] 任务 %d 执行完成", item.MessageID)

	case <-ctx.Done():
		// 服务关闭：保持 running，重启后 recoverStuckItemsV2 会退回 waiting。
		log.Printf("[SchedulerV2] 调度器关闭，任务 %d 中断", item.MessageID)
	}
}

// fail 标记任务失败并广播事件。
func (s *taskSchedulerV2) fail(item dao.MessageQueueItem, reason string) {
	_ = dao.UpdateMessageState(item.MessageID, dao.QueueStateFailed)
	PushQueueEvent(item.UserID, QueueEvent{
		Type:      "queue_item_failed",
		QueueID:   item.ID,
		MessageID: item.MessageID,
		Error:     reason,
	})
	log.Printf("[SchedulerV2] 任务 %d 失败: %s", item.MessageID, reason)
}

// ======================== 依赖判定 ========================

// dependencySatisfied 依赖任务是否已结束（done/failed/stopped 都算结束）。
func (s *taskSchedulerV2) dependencySatisfied(depMessageID int64) bool {
	depItem, err := dao.GetQueueItemByMessageID(depMessageID)
	if err != nil || depItem == nil {
		return true // 依赖不存在 → 视为已满足
	}
	switch depItem.State {
	case dao.QueueStateDone, dao.QueueStateFailed, dao.QueueStateStopped:
		return true
	default:
		return false
	}
}

// ======================== 评估（标签映射，零幻觉） ========================

// evalCandidate 一个可依赖的候选任务。
type evalCandidate struct {
	Label     string // A / B / C …（LLM 只允许返回这个）
	MessageID int64
	UserInput string
	State     dao.QueueState
	Project   string
	DependsOn int64
}

// evaluate 判断新任务是否需要等待某个未结束任务。
//
// 返回：
//   - stateText：评估说明（写入队列项并推给前端）
//   - depID：需要依赖的任务 messageID（0 表示可立即执行）
//   - evalText/project/remark：展示用文案
func (s *taskSchedulerV2) evaluate(item dao.MessageQueueItem, userInput string) (stateText string, depID int64, evalText, project, remark string) {
	candidates := s.collectCandidates(item.UserID, item.MessageID, item.SortOrder)
	project = inferProjectFromText(userInput)
	if project == "" {
		project = "未确定"
	}
	remark = summarizeRemark(userInput)

	if len(candidates) == 0 {
		return "", 0, "没有未结束的任务，可直接执行", project, remark
	}

	// ===== 确定性硬规则（优先于 LLM，杜绝反向依赖）=====
	// 若同会话里已经存在**同一项目**的 running 任务，则新任务必须排在它后面，
	// 不再交给 LLM 判断。这样“运行中的任务存在时，等待中的任务只会继续等待”，
	// 运行中的任务也不会反过来被判成依赖等待中的任务。
	if sameProjRunning := s.findSameProjectRunning(candidates, project); sameProjRunning > 0 {
		tail := s.chainTail(sameProjRunning)
		if tail <= 0 || tail == item.MessageID {
			tail = sameProjRunning
		}
		if tail != item.MessageID {
			return fmt.Sprintf("同项目任务#%d 正在运行，需等待其完成", tail), tail,
				fmt.Sprintf("同项目任务#%d 运行中，排队等待", tail), project, remark
		}
	}

	// 构造带标签的候选清单
	var sb strings.Builder
	for _, c := range candidates {
		fmt.Fprintf(&sb, "- [%s] 任务#%d（状态：%s）用户输入：%s\n", c.Label, c.MessageID, c.State, clipRunes(c.UserInput, 200))
		if c.Project != "" && c.Project != "未确定" {
			fmt.Fprintf(&sb, "      已知归属：%s\n", c.Project)
		}
	}

	prompt := fmt.Sprintf(`你是一个任务串行化判断助手。判断新任务是否必须等待某个未结束的任务完成后再执行。

判断规则：
1. 如果两个任务操作同一个项目目录/同一批文件（例如都在改 D:\code-project\AutoX，或都在改同一个前端/后端模块），它们必须串行：新任务要等待该项目上尚未结束的那个任务。
2. 如果两个任务明显属于不同项目、不同目录，或无法判断，则允许并行（返回 NONE）。
3. 如果有多个候选同属一个项目，请选择**该任务链上最后排队的那个**（通常是标签顺序最靠后的同项目任务）。

## 未结束的任务候选：
%s
## 新任务：
%s

仅返回 JSON，不要任何额外文字：
{"wait": "A" 或 "NONE", "project": "该项目归属（如 AutoX），无法判断填 未确定", "remark": "新任务的一句话备注（20 字以内）", "reason": "一句话说明（20 字以内）"}`,
		sb.String(), clipRunes(userInput, 500))

	ctx, cancel := context.WithTimeout(context.Background(), evalTimeoutV2)
	defer cancel()

	resp, err := s.callLLMForEval(ctx, item, prompt)
	if err != nil {
		// 评估失败：保守串行到最早的未结束同会话任务，避免并行踩文件
		dep := candidates[0].MessageID
		return fmt.Sprintf("评估失败(%v)，保守排队", err), dep,
			fmt.Sprintf("评估失败，保守排队到任务#%d", dep), project, remark
	}

	resp = cleanJSONBlock(resp)
	var out struct {
		Wait    string `json:"wait"`
		Project string `json:"project"`
		Remark  string `json:"remark"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(resp), &out); err != nil {
		// 解析失败同样保守串行
		dep := candidates[0].MessageID
		return fmt.Sprintf("评估结果解析失败，保守排队"), dep,
			fmt.Sprintf("评估解析失败，保守排队到任务#%d", dep), project, remark
	}

	if p := strings.TrimSpace(out.Project); p != "" && p != "未确定" {
		project = p
	}
	if r := strings.TrimSpace(out.Remark); r != "" {
		remark = r
	}

	label := strings.ToUpper(strings.TrimSpace(out.Wait))
	if label == "NONE" || label == "" || label == "0" {
		return "判断为不同项目，可并行执行", 0,
			fmt.Sprintf("可并行执行（%s）", strings.TrimSpace(out.Reason)), project, remark
	}

	// 标签 → 真实 messageID（服务端映射，杜绝幻觉 ID）
	var matched int64
	for _, c := range candidates {
		if c.Label == label {
			matched = c.MessageID
			break
		}
	}
	if matched == 0 {
		// 非法标签：视为无依赖，避免错误串行或永久等待
		log.Printf("[SchedulerV2] LLM 返回非法标签 %q，按可并行处理", label)
		return "评估返回未知标签，可并行执行", 0,
			"评估返回未知标签，可并行执行", project, remark
	}

	// 链尾聚集：若 matched 本身也在等待别的任务，一路跟到链尾，保证 FIFO
	depID = s.chainTail(matched)

	// 兜底：依赖不能是自己，也不能追回自己（防环）
	if depID == item.MessageID || depID == 0 {
		depID = matched
	}
	if depID == item.MessageID {
		log.Printf("[SchedulerV2] 任务 %d 评估出自身依赖，按可并行处理", item.MessageID)
		return "评估结果指向自身，可并行执行", 0,
			"评估结果指向自身，可并行执行", project, remark
	}

	return fmt.Sprintf("与任务#%d 同项目，需等待其完成", depID), depID,
		fmt.Sprintf("同项目，排队等待任务#%d（%s）", depID, strings.TrimSpace(out.Reason)), project, remark
}

// collectCandidates 收集可作为“依赖目标”的未结束任务，排除自身，赋予 A/B/C… 标签。
//
// 过滤规则（保证依赖链天然无环）：
//   - 保留所有 **running** 任务（它们必然已开始，排在所有 waiting 之前）；
//   - 保留 **排在自己前面**（sort_order 更小）的 waiting/evaluating 任务。
//
// 这样依赖永远指向“更早”的任务，绝不会出现「后面的任务依赖前面的、前面的又依赖后面的」
// 这种循环依赖死锁。
func (s *taskSchedulerV2) collectCandidates(userID string, selfID int64, selfSortOrder int) []evalCandidate {
	items, err := dao.ListQueueItems(userID)
	if err != nil {
		log.Printf("[SchedulerV2] 收集候选失败: %v", err)
		return nil
	}

	var out []evalCandidate
	for _, it := range items {
		if it.MessageID == selfID {
			continue
		}
		if !isDependencyCandidate(it.State, it.SortOrder, selfSortOrder) {
			continue
		}
		proj, _ := TaskProjectRemark(it.MessageID)
		if proj == "" {
			proj = inferProjectFromText(it.Text)
		}
		out = append(out, evalCandidate{
			MessageID: it.MessageID,
			UserInput: it.Text,
			State:     it.State,
			Project:   proj,
			DependsOn: it.DependsOn,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].MessageID < out[j].MessageID
	})

	for i := range out {
		out[i].Label = labelOf(i)
	}
	return out
}

// isDependencyCandidate 判断某个未结束任务是否可以成为“依赖目标”。
//
// 规则（这是修复“重启后同项目两个任务互相依赖、双双卡死”的关键之一）：
//   - running：永远可以（它必然已开始，排在任何等待者之前）；
//   - evaluating / waiting：只有当它排在自己前面（sortOrder 更小）时才可以。
//
// 这样依赖只会指向“更早”的任务，依赖图一定是 DAG，不可能成环。
func isDependencyCandidate(state dao.QueueState, sortOrder, selfSortOrder int) bool {
	switch state {
	case dao.QueueStateRunning:
		return true
	case dao.QueueStateEvaluating, dao.QueueStateWaiting:
		return sortOrder < selfSortOrder
	default:
		return false
	}
}

// findSameProjectRunning 在候选中找到同项目且处于 running 的任务，返回其 messageID（无则 0）。
func (s *taskSchedulerV2) findSameProjectRunning(candidates []evalCandidate, project string) int64 {
	if project == "" || project == "未确定" {
		return 0
	}
	var found int64
	for _, c := range candidates {
		if c.State != dao.QueueStateRunning {
			continue
		}
		if c.Project == project && c.MessageID > found {
			found = c.MessageID
		}
	}
	return found
}

// labelOf 把序号映射为标签：0→A, 1→B, … 25→Z, 26→AA。
func labelOf(i int) string {
	if i < 0 {
		return ""
	}
	if i < 26 {
		return string(rune('A' + i))
	}
	return string(rune('A'+(i/26-1))) + string(rune('A'+i%26))
}

// chainTail 从 messageID 出发，沿 depends_on 追到链尾。
// 同时防御环（最多追 64 层）。
func (s *taskSchedulerV2) chainTail(messageID int64) int64 {
	cur := messageID
	seen := map[int64]bool{}
	for depth := 0; depth < 64; depth++ {
		if seen[cur] {
			break
		}
		seen[cur] = true

		it, err := dao.GetQueueItemByMessageID(cur)
		if err != nil || it == nil {
			break
		}
		if it.DependsOn <= 0 {
			break
		}
		// 只有依赖任务仍未结束时才继续追
		dep, err := dao.GetQueueItemByMessageID(it.DependsOn)
		if err != nil || dep == nil {
			break
		}
		switch dep.State {
		case dao.QueueStateDone, dao.QueueStateFailed, dao.QueueStateStopped:
			return cur
		}
		cur = it.DependsOn
	}
	return cur
}

// callLLMForEval 评估用 LLM 调用（走 TaskManager 统一入口以便统计 token）。
func (s *taskSchedulerV2) callLLMForEval(ctx context.Context, item dao.MessageQueueItem, prompt string) (string, error) {
	tm := GetTaskManager()
	if t := tm.GetTask(item.MessageID); t != nil {
		return tm.CallLLMForTask(ctx, t, "evaluation", prompt)
	}
	// 任务尚未登记：用临时 Task 只为了 token 统计口径统一
	tmp := &Task{MessageID: item.MessageID, UserID: item.UserID}
	return tm.CallLLMForTask(ctx, tmp, "evaluation", prompt)
}

// cleanJSONBlock 去掉模型可能包裹的 markdown 代码围栏。
func cleanJSONBlock(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}