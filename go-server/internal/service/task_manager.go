package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 任务管理器 ========================
//
// 管理智能体任务的生命周期：创建 → 评估 → 运行/排队 → 完成。
//
// 核心能力：
//  1. LLM 评估：新任务提交时，调用 LLM 判断是否与当前运行中的任务属于同一项目。
//     同项目 → 排队等待（依赖运行中任务的 ID）；不同项目 → 立即并行运行。
//  2. 统一 LLM 调用：评估调用与智能体循环的 LLM 调用走同一方法，
//     按任务 ID 维度统计 token 用量（评估 / 智能体 分别独立统计）。
//  3. 依赖解析：被依赖任务完成后，自动启动排队中的后续任务。

// TaskState 任务状态
type TaskState string

const (
	TaskStatePending    TaskState = "pending"    // 刚创建，待评估
	TaskStateEvaluating TaskState = "evaluating" // 正在 LLM 评估
	TaskStateReady      TaskState = "ready"      // 评估完成，可以运行
	TaskStateRunning    TaskState = "running"    // 正在运行
	TaskStateQueued     TaskState = "queued"     // 排队中（等待依赖任务完成）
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

	// 内部字段（不序列化）
	cancel context.CancelFunc `json:"-"`
	// 任务启动回调（由 ChatStream 注入，依赖解析后自动调用）
	startFn func() `json:"-"`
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
}

// TaskSubmitResult 任务提交结果
type TaskSubmitResult struct {
	MessageID        int64     `json:"messageId"`
	State            TaskState `json:"state"`
	DependsOnMessage int64     `json:"dependsOnMessage,omitempty"`
	Evaluation       string    `json:"evaluation,omitempty"`
	EvalNote         string    `json:"evalNote,omitempty"` // 评估备注：注入给智能体的先验上下文
	Project          string    `json:"project,omitempty"`  // 该用户输入实际所属项目/归属
	Remark           string    `json:"remark,omitempty"`   // 用户输入备注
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
	TotalTokens     int   `json:"totalTokens"`
}

// EvalResult LLM 评估结果
type EvalResult struct {
	SameProject    bool   `json:"sameProject"`
	RunningMessage int64  `json:"runningMessage,omitempty"` // 运行中的 message_id
	Reason         string `json:"reason"`
	EvalNote       string `json:"evalNote,omitempty"` // 评估备注：给智能体的先验上下文摘要
	Project        string `json:"project,omitempty"`  // 该用户输入实际所属的项目/工程归属
	Remark         string `json:"remark,omitempty"`   // 用户输入备注（对该输入的意图摘要）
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

// Submit 提交新任务：创建 → LLM 评估 → 排队或就绪
func (tm *TaskManager) Submit(messageID int64, sessionID, userInput string) *TaskSubmitResult {
	task := &Task{
		MessageID: messageID,
		SessionID: sessionID,
		UserInput: userInput,
		State:     TaskStatePending,
		CreatedAt: time.Now(),
	}

	tm.mu.Lock()
	tm.tasks[messageID] = task
	tm.mu.Unlock()

	fmt.Printf("[TaskManager] 创建任务: messageID=%d (session=%s, input=%.50s...)", messageID, sessionID, userInput)

	// LLM 评估：是否与当前运行中的任务属于同一项目
	eval, err := tm.evaluate(task)
	if err != nil {
		fmt.Printf("[TaskManager] 任务 %d 评估失败: %v，默认排队\n", messageID, err)
		runningTasks := tm.GetRunningTasks()
		var depMessage int64
		if len(runningTasks) > 0 {
			earliest := runningTasks[0]
			for _, rt := range runningTasks[1:] {
				if rt.CreatedAt.Before(earliest.CreatedAt) {
					earliest = rt
				}
			}
			depMessage = earliest.MessageID
		}
		tm.mu.Lock()
		// 兜底：LLM 不可用时也要给出真实项目归属与备注
		fbProject := inferProjectFromText(userInput)
		if fbProject == "" {
			fbProject = "未确定"
		}
		fbRemark := summarizeRemark(userInput)
		task.Evaluation = fmt.Sprintf("评估失败，默认排队: %s", err)
		task.ProjectGroup = fbProject
		task.Remark = fbRemark
		persistProjectRemark(messageID, task.ProjectGroup, task.Remark)
		tm.mu.Unlock()
		return &TaskSubmitResult{
			MessageID:        messageID,
			State:            TaskStateQueued,
			DependsOnMessage: depMessage,
			Evaluation:       fmt.Sprintf("评估失败，默认排队: %s", err),
			Project:          fbProject,
			Remark:           fbRemark,
		}
	}

	if eval.SameProject && eval.RunningMessage > 0 {
		// 同项目 → 排队，依赖运行中的任务
		tm.mu.Lock()
		task.State = TaskStateQueued
		task.DependsOn = eval.RunningMessage
		task.EvalNote = eval.EvalNote
		task.ProjectGroup = eval.Project
		task.Remark = eval.Remark
		persistProjectRemark(messageID, task.ProjectGroup, task.Remark)
		task.Evaluation = evalSummary(eval)
		tm.mu.Unlock()

		fmt.Printf("[TaskManager] 任务 %d 排队等待 %d（%s）\n", messageID, eval.RunningMessage, eval.Reason)

		return &TaskSubmitResult{
			MessageID:        messageID,
			State:            TaskStateQueued,
			DependsOnMessage: eval.RunningMessage,
			Evaluation:       evalSummary(eval),
			EvalNote:         eval.EvalNote,
			Project:          eval.Project,
			Remark:           eval.Remark,
		}
	}

	// 不同项目 → 可以运行
	tm.mu.Lock()
	task.State = TaskStateReady
	task.EvalNote = eval.EvalNote
	task.ProjectGroup = eval.Project
	task.Remark = eval.Remark
	persistProjectRemark(messageID, task.ProjectGroup, task.Remark)
	task.Evaluation = evalSummary(eval)
	tm.mu.Unlock()

	fmt.Printf("[TaskManager] 任务 %d 就绪（%s）\n", messageID, eval.Reason)

	return &TaskSubmitResult{
		MessageID:  messageID,
		State:      TaskStateReady,
		Evaluation: evalSummary(eval),
		EvalNote:   eval.EvalNote,
		Project:    eval.Project,
		Remark:     eval.Remark,
	}
}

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

// evaluate 调用 LLM 评估新任务是否与当前运行的任务属于同一项目工程。
//
// 通过检索运行中任务操作的文件路径，提取项目根目录，与新任务进行对比。
// 对所有正在运行的任务逐一评估，匹配时返回最早运行的任务（使排队最早解除）。
func (tm *TaskManager) evaluate(task *Task) (*EvalResult, error) {
	runningTasks := tm.GetRunningTasks()
	if len(runningTasks) == 0 {
		return &EvalResult{
			SameProject: false,
			Reason:      "没有正在运行的任务，可以直接执行",
			Project:     "未确定（当前无运行中任务）",
			Remark:      task.UserInput,
		}, nil
	}

	// ── 按创建时间排序（最早→最新），确保稳定顺序 ──
	sort.Slice(runningTasks, func(i, j int) bool {
		return runningTasks[i].CreatedAt.Before(runningTasks[j].CreatedAt)
	})

	// ── 构建运行中任务的项目工程信息 ──
	var taskList strings.Builder
	for i, rt := range runningTasks {
		fmt.Fprintf(&taskList, "### 运行中的任务 %d（消息ID: %d，开始时间: %s）\n", i+1, rt.MessageID, rt.CreatedAt.Format("15:04:05"))
		fmt.Fprintf(&taskList, "- 用户输入: %s\n", rt.UserInput)

		// 检索该任务的执行日志，提取操作的文件路径，推断项目工程。
		// 注意：execution_logs.message_id 存的是助手消息 ID；任务/依赖 ID 用的是用户消息 ID。
		// 两者不能混用，否则评估会一直看不到实际文件操作，导致同项目依赖判断错误。
		hasFileInfo := false
		logMessageID := rt.AssistantMessageID
		if logMessageID <= 0 {
			logMessageID = rt.MessageID // 兼容旧数据/尚未创建助手消息的任务
		}
		if logMessageID > 0 {
			logs, err := dao.GetExecutionLogsByMessage(rt.SessionID, logMessageID)
			if err == nil && len(logs) > 0 {
				files := extractFilesFromLogs(logs)
				if len(files) > 0 {
					hasFileInfo = true
					fmt.Fprintf(&taskList, "- 操作的文件: %s\n", strings.Join(files, ", "))
					// 提取项目根目录
					roots := extractProjectRoots(files)
					if len(roots) > 0 {
						fmt.Fprintf(&taskList, "- 项目工程目录: %s\n", strings.Join(roots, ", "))
					}
				}
			}
		}
		// 如果没有执行日志，提示 LLM 根据用户输入推断项目归属
		if !hasFileInfo && rt.UserInput != "" {
			fmt.Fprintf(&taskList, "- （尚无文件操作记录，请根据用户输入推断项目归属）\n")
		}
		taskList.WriteString("\n")
	}

	// ── 构建新任务的上下文 ──
	var newTaskContext strings.Builder
	fmt.Fprintf(&newTaskContext, "用户请求: %s\n", task.UserInput)
	// 检索新任务对话历史中涉及的文件路径
	newEntries := dao.GetRecentHistory(task.SessionID, 3)
	if len(newEntries) > 0 {
		newTaskContext.WriteString("最近对话:\n")
		for _, e := range newEntries {
			fmt.Fprintf(&newTaskContext, "  · 用户: %s\n", e.UserContent)
		}
	}

	prompt := fmt.Sprintf(`你是一个项目工程分类助手。请**逐一对比**以下新的用户请求与**每一个**当前正在运行的任务，判断是否属于同一个项目工程。

判断标准：
- "同一个项目工程" 意味着两个任务操作的是同一个项目目录下的代码/文件（如 D:\\code-project\\AutoX）
- 如果文件路径前缀相同（同一个项目根目录），则属于同一个项目工程
- 如果用户请求明确指向不同项目（如一个操作 AutoX，一个操作 bi-agent），则不属于同一项目工程
- 如果无法从上下文确定项目工程归属，默认视为不同项目工程（允许并行执行）
- **重要**：如果有多个运行中任务与新请求属于同一项目工程，请返回**消息ID最小**（即最早运行）的那个任务

## 当前正在运行的任务（按时间排序，最上面的最早运行）：
%s

## 新的用户请求：
%s

请逐一核对每个运行中任务，判断新的请求是否与某个任务属于同一个项目工程。
仅返回 JSON 对象，格式如下（不要包含其他内容）：
{"sameProject": true/false, "runningMessage": 匹配的消息ID数字（多个匹配时返回最早运行的那个ID）或0, "project": "该用户请求实际所属的项目工程名或根目录（如 AutoX），无法确定则填 未确定", "remark": "对该用户输入的一句话备注（20字以内，概括其目的/意图）", "reason": "简要说明原因（20字以内）"}`,
		taskList.String(), newTaskContext.String())

	// 通过统一 LLM 调用方法进行评估（token 记到该任务的 eval 维度）
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := tm.CallLLMForTask(ctx, task, "evaluation", prompt)
	if err != nil {
		return nil, fmt.Errorf("LLM 评估调用失败: %w", err)
	}

	// 解析 JSON 响应
	resp = strings.TrimSpace(resp)
	resp = strings.TrimPrefix(resp, "```json")
	resp = strings.TrimPrefix(resp, "```")
	resp = strings.TrimSuffix(resp, "```")
	resp = strings.TrimSpace(resp)

	var result EvalResult
	if err := json.Unmarshal([]byte(resp), &result); err != nil {
		return nil, fmt.Errorf("评估结果解析失败: %w", err)
	}

	// ── 二次确认：如果 LLM 返回的 runningMessage 不是最早的同项目运行中任务，
	//    取所有运行中任务中消息ID最小的那个（确保依赖最早解除） ──
	if result.SameProject && result.RunningMessage > 0 {
		var earliestRunningID int64 = -1
		for _, rt := range runningTasks {
			if rt.MessageID == result.RunningMessage {
				earliestRunningID = result.RunningMessage
				break
			}
		}
		// 如果 LLM 返回的 ID 不在运行中列表（任务可能已结束），取最小运行中 ID
		if earliestRunningID == -1 && len(runningTasks) > 0 {
			earliestRunningID = runningTasks[0].MessageID
			fmt.Printf("[TaskManager] LLM 返回的 runningMessage=%d 不在运行中，回退到最早运行的任务 %d\n",
				result.RunningMessage, earliestRunningID)
			result.RunningMessage = earliestRunningID
		} else if earliestRunningID == -1 {
			// 完全没有运行中任务了
			result.SameProject = false
			result.RunningMessage = 0
			result.Reason = "运行中任务已全部完成，可以直接执行"
		}
	}

	// LLM 未给出时兜底：归属与备注必须落到每个输入上
	if strings.TrimSpace(result.Project) == "" || result.Project == "未确定" {
		if p := inferProjectFromText(task.UserInput); p != "" {
			result.Project = p
		}
	}
	if strings.TrimSpace(result.Remark) == "" {
		result.Remark = summarizeRemark(task.UserInput)
	}
	fmt.Printf("[TaskManager] 评估完成: sameProject=%v, runningMessage=%d, reason=%s\n",
		result.SameProject, result.RunningMessage, result.Reason)
	return &result, nil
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

// addTokenUsage 累加 token 用量
func (tm *TaskManager) addTokenUsage(messageID int64, category string, usage *Usage) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	task, ok := tm.tasks[messageID]
	if !ok {
		return
	}

	switch category {
	case "evaluation":
		task.EvalPromptTokens += usage.PromptTokens
		task.EvalCompletionTokens += usage.CompletionTokens
	case "agent":
		task.AgentPromptTokens += usage.PromptTokens
		task.AgentCompletionTokens += usage.CompletionTokens
	}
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

// SetStartFn 设置任务的启动回调（依赖解析后自动调用）
func (tm *TaskManager) SetStartFn(messageID int64, fn func()) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	task, ok := tm.tasks[messageID]
	if !ok {
		return
	}
	task.startFn = fn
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

	// 检查并启动依赖此任务的排队任务
	tm.startDependentTasks(messageID)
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

// StopTask 停止运行中的任务
//
// 【执行顺序：先停后收尾】
// 只做三件必须在返回前完成的事：切换内存状态、取出 cancel、释放锁，然后 cancel()。
// 这些都是微秒级操作，所以 StopTask 能立刻返回，前端据返回值即可确认停止生效。
//
// 依赖链检查（startDependentTasks 需要遍历任务表并可能触发排队任务的启动回调）
// 放到 goroutine 异步执行：它属于「停止后的调度收尾」，不该阻塞停止请求本身。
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

	// 异步检查依赖链：排队任务可能需要转而依赖其它任务或直接启动。
	// 放到 goroutine 里，保证 StopTask 的调用方（HTTP handler）不被调度逻辑拖慢。
	go tm.startDependentTasks(messageID)
	return true
}

// startDependentTasks 查找并启动依赖指定任务的排队任务
func (tm *TaskManager) startDependentTasks(completedMessageID int64) {
	tm.mu.RLock()
	var toStart []*Task
	for _, task := range tm.tasks {
		if task.State == TaskStateQueued && task.DependsOn == completedMessageID {
			toStart = append(toStart, task)
		}
	}
	tm.mu.RUnlock()

	for _, task := range toStart {
		tm.mu.Lock()
		task.State = TaskStateReady
		task.DependsOn = 0 // 依赖已解除
		startFn := task.startFn
		tm.mu.Unlock()

		fmt.Printf("[TaskManager] 依赖解除，任务 %d 就绪\n", task.MessageID)

		// 调用启动回调
		if startFn != nil {
			go startFn()
		}
	}
}

// GetTask 获取单个任务
func (tm *TaskManager) GetTask(messageID int64) *Task {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return tm.tasks[messageID]
}

// GetRunningTasks 获取所有运行中的任务
func (tm *TaskManager) GetRunningTasks() []*Task {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	var result []*Task
	for _, t := range tm.tasks {
		if t.State == TaskStateRunning {
			result = append(result, t)
		}
	}
	return result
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

// extractFilesFromLogs 从执行日志中提取操作的文件路径。
// 查找 action 事件（工具调用）的 ToolArgs 中常见的文件路径参数。
func extractFilesFromLogs(logs []dao.ExecutionLog) []string {
	seen := map[string]bool{}
	var files []string

	for _, l := range logs {
		if l.EventType != "action" {
			continue
		}
		args, ok := l.ToolArgs.(string)
		if !ok || args == "" {
			continue
		}
		// 尝试解析 JSON 参数，提取常见路径字段
		var argsMap map[string]any
		if err := json.Unmarshal([]byte(args), &argsMap); err != nil {
			continue
		}
		// 常见的文件路径参数名
		pathKeys := []string{"path", "file", "filePath", "file_path", "filepath", "source", "target", "output"}
		for _, key := range pathKeys {
			if v, ok := argsMap[key]; ok {
				if s, ok := v.(string); ok && s != "" && !seen[s] {
					seen[s] = true
					files = append(files, s)
				}
			}
		}
		// 限制返回数量，避免提示词过长
		if len(files) >= 10 {
			break
		}
	}
	return files
}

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

// extractToolsFromLogs 从执行日志中提取使用的工具名称（去重）。
func extractToolsFromLogs(logs []dao.ExecutionLog) []string {
	seen := map[string]bool{}
	var tools []string

	for _, l := range logs {
		if l.EventType != "action" {
			continue
		}
		name, ok := l.ToolName.(string)
		if !ok || name == "" || seen[name] {
			continue
		}
		seen[name] = true
		tools = append(tools, name)
	}
	return tools
}

// ResetIncompleteTasksOnBoot 服务启动时重置残留的中断任务状态。
// 上次运行崩溃或强制关闭时，部分助手消息有执行日志但缺少终止事件，
// 调用 dao 层写入 stopped 标记，使前端显示「已停止」而非空白。
func ResetIncompleteTasksOnBoot() {
	if err := dao.ResetIncompleteTasksOnBoot(); err != nil {
		fmt.Printf("[TaskManager] 重置中断任务状态失败: %v\n", err)
	}
}

// evalSummary 生成评估结果文案：归属 + 备注 + 原因
func evalSummary(e *EvalResult) string {
	project := e.Project
	if project == "" {
		project = "未确定"
	}
	parts := []string{"归属：" + project}
	if e.Remark != "" {
		parts = append(parts, "备注："+e.Remark)
	}
	if e.Reason != "" {
		parts = append(parts, "原因："+e.Reason)
	}
	return strings.Join(parts, "；")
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
