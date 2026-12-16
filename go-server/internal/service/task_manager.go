package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 任务管理器 ========================
//
// 管理智能体任务的运行时状态与 token 统计。
//
// 说明：任务排队/依赖调度已全部迁到 scheduler_v2.go（v2 调度器），
// 本文件不再承担「提交时 LLM 评估 + 依赖链解锁」的 v1 职责，只保留：
//  1. 任务注册表：任务 = 用户消息 ID，记录运行状态、归属、备注、token 用量；
//  2. 统一 LLM 调用入口：评估调用与智能体循环的 LLM 调用走同一方法，
//     按任务 ID 维度统计 token 用量（评估 / 智能体 分别独立统计）。

// TaskState 任务状态
type TaskState string

const (
	TaskStateReady      TaskState = "ready"      // 评估完成，可以运行
	TaskStateRunning    TaskState = "running"    // 正在运行
	TaskStateDone       TaskState = "done"       // 已完成
	TaskStateFailed     TaskState = "failed"     // 失败
	TaskStateStopped    TaskState = "stopped"    // 已停止
)

// Task 智能体任务
type Task struct {
	MessageID    int64     `json:"messageId"` // 用户消息 ID（作为任务唯一标识和依赖 ID）
	SessionID    string    `json:"sessionId"`
	UserInput    string    `json:"userInput"`
	State        TaskState `json:"state"`
	DependsOn    int64     `json:"dependsOn,omitempty"`    // 依赖的用户 message_id
	ProjectGroup string    `json:"projectGroup,omitempty"` // 项目分组标识
	EvalNote     string    `json:"evalNote,omitempty"`     // 评估备注：注入给智能体的先验上下文
	Remark       string    `json:"remark,omitempty"`       // 用户输入备注
	Evaluation   string    `json:"evaluation,omitempty"`   // 评估结果文案（归属/备注/原因）
	CreatedAt    time.Time `json:"createdAt"`
	StartedAt    time.Time `json:"startedAt,omitempty"`
	FinishedAt   time.Time `json:"finishedAt,omitempty"`
	TotalRounds  int       `json:"totalRounds"`

	// Token 统计（分维度）
	EvalPromptTokens      int `json:"evalPromptTokens"`
	EvalCompletionTokens  int `json:"evalCompletionTokens"`
	AgentPromptTokens     int `json:"agentPromptTokens"`
	AgentCompletionTokens int `json:"agentCompletionTokens"`

	// 费用统计（按模型单价累计，未配置价时恒为 0）
	TotalCost float64 `json:"totalCost"`

	// 内部字段（不序列化）
	cancel context.CancelFunc `json:"-"`
	// 执行日志实际挂在助手消息上；评估同项目时必须用它查日志，不能再用用户消息 ID 查。
	AssistantMessageID int64 `json:"-"`
}

// TaskInfo 对外暴露的任务信息（安全子集）
type TaskInfo struct {
	MessageID             int64     `json:"messageId"`
	AssistantMessageID    int64     `json:"assistantMessageId,omitempty"`
	SessionID             string    `json:"sessionId"`
	UserInput             string    `json:"userInput"`
	State                 TaskState `json:"state"`
	DependsOn             int64     `json:"dependsOn,omitempty"`
	ProjectGroup          string    `json:"projectGroup,omitempty"`
	EvalNote              string    `json:"evalNote,omitempty"`
	Remark                string    `json:"remark,omitempty"`
	Evaluation            string    `json:"evaluation,omitempty"`
	CreatedAt             string    `json:"createdAt"`
	StartedAt             string    `json:"startedAt,omitempty"`
	FinishedAt            string    `json:"finishedAt,omitempty"`
	TotalRounds           int       `json:"totalRounds"`
	EvalPromptTokens      int       `json:"evalPromptTokens"`
	EvalCompletionTokens  int       `json:"evalCompletionTokens"`
	AgentPromptTokens     int       `json:"agentPromptTokens"`
	AgentCompletionTokens int       `json:"agentCompletionTokens"`
	TotalTokens           int       `json:"totalTokens"`
	TotalCost             float64   `json:"totalCost"`
}

// TaskTokenStats 任务 token 统计
type TaskTokenStats struct {
	MessageID       int64 `json:"messageId"`
	EvalTokens      int   `json:"evalTokens"`
	EvalPrompt      int   `json:"evalPrompt"`
	EvalCompletion  int   `json:"evalCompletion"`
	AgentTokens     int   `json:"agentTokens"`
	AgentPrompt     int   `json:"agentPrompt"`
	AgentCompletion int   `json:"agentCompletion"`
	TotalTokens     int     `json:"totalTokens"`
	TotalCost       float64 `json:"totalCost"`
}

// TaskManager 管理所有智能体任务
type TaskManager struct {
	mu    sync.RWMutex
	tasks map[int64]*Task // key: message_id
}

var taskManager = &TaskManager{
	tasks: make(map[int64]*Task),
}

// GetTaskManager 返回全局任务管理器
func GetTaskManager() *TaskManager { return taskManager }

// SubmitWithoutEval 提交任务时跳过 LLM 评估（无运行中任务时直接就绪）
func (tm *TaskManager) SubmitWithoutEval(messageID int64, sessionID, userInput, project, remark string) {
	task := &Task{
		MessageID:    messageID,
		SessionID:    sessionID,
		UserInput:    userInput,
		ProjectGroup: project,
		Remark:       remark,
		State:        TaskStateReady,
		CreatedAt:    time.Now(),
	}
	tm.mu.Lock()
	tm.tasks[messageID] = task
	tm.mu.Unlock()
	persistProjectRemark(messageID, project, remark)
	fmt.Printf("[TaskManager] 创建任务(跳过评估): messageID=%d (session=%s)\n", messageID, sessionID)
}

// CallLLMForTask 统一 LLM 调用方法（所有 LLM 调用都走此方法）
//
// category 标识调用类别：
//   - "evaluation" → token 计入 EvalPromptTokens / EvalCompletionTokens
//   - "agent"      → token 计入 AgentPromptTokens / AgentCompletionTokens
//
// 此方法封装：构建消息 → 调用 LLM → 追踪 token → 返回内容。
func (tm *TaskManager) CallLLMForTask(ctx context.Context, task *Task, category string, prompt string) (string, error) {
	cfg := GetAIConfig()
	if cfg.APIKey == "" {
		return "", fmt.Errorf("未配置 API Key")
	}
	client := NewLLMClient(cfg)

	messages := []ChatMessage{
		{Role: "user", Content: prompt},
	}

	var resp *ChatResponse
	err := WithRetry(fmt.Sprintf("Task-%d-%s", task.MessageID, category), func() error {
		var e error
		resp, e = client.Chat(ctx, messages)
		return e
	})
	if err != nil {
		return "", err
	}

	// Token 追踪
	if resp.Usage != nil {
		tm.addTokenUsage(task.MessageID, category, resp.Usage)
	}

	return resp.Content, nil
}

// CallLLMWithMessages 统一 LLM 调用（多消息版本，供 agentLoop 使用）
func (tm *TaskManager) CallLLMWithMessages(ctx context.Context, task *Task, category string, messages []ChatMessage) (*ChatResponse, error) {
	cfg := GetAIConfig()
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("未配置 API Key")
	}
	client := NewLLMClient(cfg)

	var resp *ChatResponse
	err := WithRetry(fmt.Sprintf("Task-%d-%s", task.MessageID, category), func() error {
		var e error
		resp, e = client.Chat(ctx, messages)
		return e
	})
	if err != nil {
		return nil, err
	}

	// Token 追踪
	if resp.Usage != nil {
		tm.addTokenUsage(task.MessageID, category, resp.Usage)
	}

	return resp, nil
}

// addTokenUsage 累加 token 用量，并返回本次调用折算的费用。
//
// 返回值供调用方填进下发前端的 usage.cost；模型未配置单价时恒为 0。
func (tm *TaskManager) addTokenUsage(messageID int64, category string, usage *Usage) float64 {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	task, ok := tm.tasks[messageID]
	if !ok {
		return 0
	}

	switch category {
	case "evaluation":
		task.EvalPromptTokens += usage.PromptTokens
		task.EvalCompletionTokens += usage.CompletionTokens
	case "agent":
		task.AgentPromptTokens += usage.PromptTokens
		task.AgentCompletionTokens += usage.CompletionTokens
	}

	// 费用累计：按当前激活模型的单价（每百万 token）计价。
	// 未配置单价（两者皆 <= 0）时不累加，TotalCost 保持 0。
	if price := GetModelPrice(); !price.IsZero() {
		cost := float64(usage.PromptTokens)/1e6*price.InputPerM +
			float64(usage.CompletionTokens)/1e6*price.OutputPerM
		task.TotalCost += cost
		return cost
	}
	return 0
}

// StartTask 将任务标记为运行中
func (tm *TaskManager) StartTask(messageID int64, cancel context.CancelFunc) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	task, ok := tm.tasks[messageID]
	if !ok {
		return
	}
	task.State = TaskStateRunning
	task.StartedAt = time.Now()
	task.cancel = cancel

	fmt.Printf("[TaskManager] 任务 %d 开始运行\n", messageID)
}

// SetTaskAssistantMessageID 记录任务运行时创建的助手消息 ID。
// 依赖 ID 仍然使用用户消息 ID，但执行日志存在助手消息 ID 上，评估时必须分开处理。
// SetTaskEvaluation 写入评估结论文案（队列项展示用）。
// 放在 TaskManager 而不是队列层，保证评估结果随任务生命周期统一保存。
func (tm *TaskManager) SetTaskEvaluation(messageID int64, evaluation string) {
	if messageID <= 0 || evaluation == "" {
		return
	}
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if task, ok := tm.tasks[messageID]; ok {
		task.Evaluation = evaluation
	}
}

func (tm *TaskManager) SetTaskAssistantMessageID(messageID int64, assistantMessageID int64) {
	if messageID <= 0 || assistantMessageID <= 0 {
		return
	}
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if task, ok := tm.tasks[messageID]; ok {
		task.AssistantMessageID = assistantMessageID
		fmt.Printf("[TaskManager] 任务 %d 绑定助手消息 %d\n", messageID, assistantMessageID)
	}
}
// CompleteTask 标记任务完成，并检查依赖链启动排队任务
func (tm *TaskManager) CompleteTask(messageID int64, totalRounds int) {
	tm.mu.Lock()
	task, ok := tm.tasks[messageID]
	if !ok {
		tm.mu.Unlock()
		return
	}
	task.State = TaskStateDone
	task.FinishedAt = time.Now()
	task.TotalRounds = totalRounds
	tm.mu.Unlock()

	fmt.Printf("[TaskManager] 任务 %d 完成 (%d 轮, eval=%d+%d, agent=%d+%d tokens)\n",
		messageID, totalRounds,
		task.EvalPromptTokens, task.EvalCompletionTokens,
		task.AgentPromptTokens, task.AgentCompletionTokens)
}

// FailTask 标记任务失败
func (tm *TaskManager) FailTask(messageID int64, reason string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	task, ok := tm.tasks[messageID]
	if !ok {
		return
	}
	task.State = TaskStateFailed
	task.FinishedAt = time.Now()

	fmt.Printf("[TaskManager] 任务 %d 失败: %s\n", messageID, reason)
}

// StopTask 停止运行中的任务。
//
// 只做必须在返回前完成的事：切换内存状态、取出 cancel、释放锁，然后 cancel()。
// 这些都是微秒级操作，所以 StopTask 能立刻返回，前端据返回值即可确认停止生效。
//
// 依赖链的后续调度由 v2 调度器（scheduler_v2.go）在下一轮 tick 中按数据库状态处理，
// 本方法不再负责任何排队任务的启动。
func (tm *TaskManager) StopTask(messageID int64) bool {
	tm.mu.Lock()
	task, ok := tm.tasks[messageID]
	if !ok || task.State != TaskStateRunning || task.cancel == nil {
		tm.mu.Unlock()
		return false
	}
	cancel := task.cancel
	task.State = TaskStateStopped
	task.FinishedAt = time.Now()
	tm.mu.Unlock()

	// 立刻中断执行上下文：agentLoop / 流式回调 / wait_for 都会在下一个检查点退出
	cancel()
	fmt.Printf("[TaskManager] 任务 %d 已停止\n", messageID)
	return true
}
// GetTask 获取单个任务
func (tm *TaskManager) GetTask(messageID int64) *Task {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return tm.tasks[messageID]
}
// GetAllTasks 获取所有任务（最近 N 个）
func (tm *TaskManager) GetAllTasks(limit int) []TaskInfo {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	tasks := make([]*Task, 0, len(tm.tasks))
	for _, t := range tm.tasks {
		tasks = append(tasks, t)
	}

	// 按创建时间倒序
	for i := 0; i < len(tasks)-1; i++ {
		for j := i + 1; j < len(tasks); j++ {
			if tasks[j].CreatedAt.After(tasks[i].CreatedAt) {
				tasks[i], tasks[j] = tasks[j], tasks[i]
			}
		}
	}

	if limit > 0 && len(tasks) > limit {
		tasks = tasks[:limit]
	}

	result := make([]TaskInfo, len(tasks))
	for i, t := range tasks {
		result[i] = tm.toTaskInfo(t)
	}
	return result
}

// GetTokenStats 获取任务的 token 统计
func (tm *TaskManager) GetTokenStats(messageID int64) *TaskTokenStats {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	task, ok := tm.tasks[messageID]
	if !ok {
		return nil
	}

	return &TaskTokenStats{
		MessageID:       messageID,
		EvalTokens:      task.EvalPromptTokens + task.EvalCompletionTokens,
		EvalPrompt:      task.EvalPromptTokens,
		EvalCompletion:  task.EvalCompletionTokens,
		AgentTokens:     task.AgentPromptTokens + task.AgentCompletionTokens,
		AgentPrompt:     task.AgentPromptTokens,
		AgentCompletion: task.AgentCompletionTokens,
		TotalTokens:     task.EvalPromptTokens + task.EvalCompletionTokens + task.AgentPromptTokens + task.AgentCompletionTokens,
		TotalCost:       task.TotalCost,
	}
}

// CleanupOldTasks 清理已完成且超过指定时间的任务
func (tm *TaskManager) CleanupOldTasks(maxAge time.Duration) int {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	now := time.Now()
	count := 0
	for id, t := range tm.tasks {
		if t.State == TaskStateDone || t.State == TaskStateFailed || t.State == TaskStateStopped {
			if !t.FinishedAt.IsZero() && now.Sub(t.FinishedAt) > maxAge {
				delete(tm.tasks, id)
				count++
			}
		}
	}
	if count > 0 {
		fmt.Printf("[TaskManager] 清理 %d 个过期任务\n", count)
	}
	return count
}

// toTaskInfo 转换为对外暴露的任务信息
func (tm *TaskManager) toTaskInfo(t *Task) TaskInfo {
	info := TaskInfo{
		MessageID:             t.MessageID,
		AssistantMessageID:    t.AssistantMessageID,
		SessionID:             t.SessionID,
		UserInput:             t.UserInput,
		State:                 t.State,
		DependsOn:             t.DependsOn,
		ProjectGroup:          t.ProjectGroup,
		EvalNote:              t.EvalNote,
		Remark:                t.Remark,
		Evaluation:            t.Evaluation,
		TotalRounds:           t.TotalRounds,
		EvalPromptTokens:      t.EvalPromptTokens,
		EvalCompletionTokens:  t.EvalCompletionTokens,
		AgentPromptTokens:     t.AgentPromptTokens,
		AgentCompletionTokens: t.AgentCompletionTokens,
		TotalTokens:           t.EvalPromptTokens + t.EvalCompletionTokens + t.AgentPromptTokens + t.AgentCompletionTokens,
		TotalCost:             t.TotalCost,
		CreatedAt:             t.CreatedAt.Format(time.RFC3339),
	}
	if !t.StartedAt.IsZero() {
		info.StartedAt = t.StartedAt.Format(time.RFC3339)
	}
	if !t.FinishedAt.IsZero() {
		info.FinishedAt = t.FinishedAt.Format(time.RFC3339)
	}
	return info
}

// ======================== 评估辅助函数 ========================

// extractProjectRoots 从文件路径列表中提取项目根目录。
// 通过分析路径中常见的项目标识目录（如 src/、go-server/、frontend/、go.mod、package.json 等），
// 推断出项目工程的根目录路径。
func extractProjectRoots(files []string) []string {
	seen := map[string]bool{}
	var roots []string

	// 项目标识目录/文件的关键词
	projectMarkers := []string{
		"/src/", "/go-server/", "/frontend/", "/internal/", "/cmd/",
		"go.mod", "package.json", "pom.xml", "build.gradle",
		"Cargo.toml", "requirements.txt", "setup.py",
	}

	for _, f := range files {
		// 统一使用正斜杠
		normalized := strings.ReplaceAll(f, "\\", "/")

		for _, marker := range projectMarkers {
			idx := strings.Index(normalized, marker)
			if idx > 0 {
				root := normalized[:idx]
				// 清理尾部斜杠
				root = strings.TrimRight(root, "/")
				if !seen[root] {
					seen[root] = true
					roots = append(roots, root)
				}
				break
			}
		}

		// 限制返回数量
		if len(roots) >= 5 {
			break
		}
	}

	// 如果通过标记没找到，尝试提取路径前缀（取前两级目录）
	if len(roots) == 0 {
		for _, f := range files {
			normalized := strings.ReplaceAll(f, "\\", "/")
			parts := strings.SplitN(normalized, "/", 4)
			if len(parts) >= 3 {
				root := strings.Join(parts[:3], "/")
				if !seen[root] {
					seen[root] = true
					roots = append(roots, root)
				}
			}
			if len(roots) >= 3 {
				break
			}
		}
	}

	return roots
}

// ResetIncompleteTasksOnBoot 服务启动时重置残留的中断任务状态。
// 上次运行崩溃或强制关闭时，部分助手消息有执行日志但缺少终止事件，
// 调用 dao 层写入 stopped 标记，使前端显示「已停止」而非空白。
func ResetIncompleteTasksOnBoot() {
	if err := dao.ResetIncompleteTasksOnBoot(); err != nil {
		fmt.Printf("[TaskManager] 重置中断任务状态失败: %v\n", err)
	}
}

// inferProjectFromText 从一段文本中提取项目归属（盘符路径）。
// 找不到路径时返回空字符串。
func inferProjectFromText(text string) string {
	runes := []rune(text)
	for i := 0; i+2 < len(runes); i++ {
		if runes[i+1] == ':' && runes[i+2] == '\\' {
			start := i
			end := start
			for end < len(runes) {
				c := runes[end]
				if c == ' ' || c == '\n' || c == '\t' || c == '"' || c == '，' || c == '。' || c == '；' {
					break
				}
				end++
			}
			path := string(runes[start:end])
			if roots := extractProjectRoots([]string{path}); len(roots) > 0 {
				return roots[0]
			}
			return path
		}
	}
	return ""
}

// summarizeRemark 生成用户输入备注（取首行、不超过 40 个字符）。
func summarizeRemark(text string) string {
	text = strings.TrimSpace(text)
	if idx := strings.IndexAny(text, "\n"); idx >= 0 {
		text = text[:idx]
	}
	runes := []rune(text)
	if len(runes) > 40 {
		return string(runes[:40]) + "…"
	}
	return text
}

// TaskProjectRemark 返回任务的项目归属与备注。
//
// 内存中存活的运行任务优先；任务已结束/被清理时回落到数据库，保证历史记录仍可展示。
func TaskProjectRemark(messageID int64) (project, remark string) {
	taskManager.mu.RLock()
	if t, ok := taskManager.tasks[messageID]; ok && t != nil {
		project, remark = t.ProjectGroup, t.Remark
		taskManager.mu.RUnlock()
		if project != "" || remark != "" {
			return project, remark
		}
	} else {
		taskManager.mu.RUnlock()
	}
	// 回落数据库
	if p, r, err := dao.GetMessageProjectRemark(messageID); err == nil {
		return p, r
	}
	return project, remark
}

// RegisterTestTask 仅供测试：注册一个带归属/备注的任务（模拟运行态）。
func (tm *TaskManager) RegisterTestTask(messageID int64, sessionID, project, remark string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.tasks[messageID] = &Task{
		MessageID:    messageID,
		SessionID:    sessionID,
		State:        TaskStateRunning,
		ProjectGroup: project,
		Remark:       remark,
		CreatedAt:    time.Now(),
	}
}

// UnregisterTestTask 仅供测试：移除测试任务。
func (tm *TaskManager) UnregisterTestTask(messageID int64) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	delete(tm.tasks, messageID)
}

// persistProjectRemark 把用户输入的项目归属与备注写入数据库（供历史查询持久展示）。
func persistProjectRemark(messageID int64, project, remark string) {
	if messageID <= 0 {
		return
	}
	if err := dao.UpdateMessageProjectRemark(messageID, project, remark); err != nil {
		fmt.Printf("[TaskManager] 持久化归属/备注失败 messageID=%d: %v", messageID, err)
	}
}