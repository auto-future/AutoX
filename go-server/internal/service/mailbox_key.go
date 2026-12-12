package service

// mailboxIDFor 计算一个任务应使用的信箱键。
//
// 这是 v2 与 v1 的核心区别，也是「发送多个任务后 messageId 匹配错误」的根治点：
//
//   - 有用户消息 ID 时，键 = "msg:<messageID>"，不同任务的信箱彼此隔离；
//   - 没有消息 ID 的临时对话（如纯问答），退化为一枚一次性随机键，
//     同样不会与其它任务共用。
//
// 关键约束：**绝不返回 sessionID 本身**。一旦用 sessionID 作为信箱键，
// 同一会话内的所有任务就会共享一个信箱，某个任务的 wait_for 可能抢走
// 本该交给另一个任务的补充输入——这正是 v1 的故障根源。
func mailboxIDFor(messageID int64, sessionID string) string {
	if key := MessageTaskKey(messageID); key != "" {
		return key
	}
	return NewEphemeralTaskKey(sessionID)
}
