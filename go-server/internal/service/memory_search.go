package service

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== searchMemory 混合语义检索（向量 + 关键词） ========================
//
// 设计目标：searchMemory 各 scope 统一走「向量语义召回 + 关键词过滤增强」的混合检索，
// 不再出现「只做关键词 LIKE 匹配」的路径。
//
// 混合打分（两路融合）：
//   向量语义分 = cosine(queryVec, docVec)           —— 语义相近即召回（自然语言可命中）
//   关键词分   = 关键词命中覆盖率打分（同原逻辑）      —— 精准词命中优先（过滤噪声）
//   综合分     = 0.6 * 向量分 + 0.4 * 关键词分
//
// 召回门槛：向量分 >= 阈值 或 关键词命中覆盖率达标，满足其一即进入结果（二者都能召回）。
// 当 BGE 服务不可用（query 无法向量化）时，自动降级为纯关键词检索，保证功能不中断。

const (
	// memVectorThreshold 向量相似度召回阈值
	memVectorThreshold = 0.35

	// memVectorWeight 综合分中向量语义分的权重
	memVectorWeight = 0.6

	// memKeywordWeight 综合分中关键词分的权重
	memKeywordWeight = 0.4

	// memEmbedTextLimit 参与向量化的文本最大字符数（避免工具结果全文过长拖慢 embedding）
	memEmbedTextLimit = 900

	// memVectorCacheMax 向量缓存条目上限（超出后淘汰最旧条目）
	memVectorCacheMax = 20000
)

// ======================== 通用向量缓存 ========================

// memVecEntry 一条文本的向量缓存项

type memVecEntry struct {
	hash string // 文本 sha1 指纹
	vec  []float64
}

// memVecCache 文本向量进程内缓存（key = 表名:主键），按文本指纹判断失效。
type memVecCache struct {
	mu    sync.Mutex
	items map[string]memVecEntry
	order []string // 插入顺序（简单 FIFO 淘汰）
}

var memVectors = &memVecCache{items: map[string]memVecEntry{}}

// embedTextsCached 批量获取缓存向量，缺失部分调用 BGE 批量向量化后回填。
// 入参的 keys/texts 一一对应；返回与 texts 等长的向量切片（不可向量化的位置为 nil）。
func embedTextsCached(keys, texts []string) [][]float64 {
	out := make([][]float64, len(texts))
	if len(texts) == 0 {
		return out
	}

	// 1) 先取缓存
	missingIdx := make([]int, 0)
	missingTexts := make([]string, 0)
	missingHashes := make([]string, 0)

	memVectors.mu.Lock()
	for i, t := range texts {
		h := textFingerprint(t)
		e, ok := memVectors.items[keys[i]]
		if ok && e.hash == h && len(e.vec) > 0 {
			out[i] = e.vec
			continue
		}
		missingIdx = append(missingIdx, i)
		missingTexts = append(missingTexts, t)
		missingHashes = append(missingHashes, h)
	}
	memVectors.mu.Unlock()

	if len(missingTexts) == 0 {
		return out
	}

	// 2) 缺失部分批量向量化
	vecs := GetEmbeddingEngine().EmbedBatch(missingTexts)

	memVectors.mu.Lock()
	for j, idx := range missingIdx {
		if j >= len(vecs) || len(vecs[j]) == 0 {
			continue
		}
		out[idx] = vecs[j]
		k := keys[idx]
		if _, exists := memVectors.items[k]; !exists {
			memVectors.order = append(memVectors.order, k)
		}
		memVectors.items[k] = memVecEntry{hash: missingHashes[j], vec: vecs[j]}
	}
	// 3) 超出上限时按 FIFO 淘汰
	for len(memVectors.order) > memVectorCacheMax {
		old := memVectors.order[0]
		memVectors.order = memVectors.order[1:]
		delete(memVectors.items, old)
	}
	memVectors.mu.Unlock()

	return out
}

// textFingerprint 文本指纹（sha1 前 16 位十六进制），用于判断缓存失效。
func textFingerprint(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// clipForEmbedding 截断用于向量化的文本（超出部分丢弃，仅影响向量精度，不影响展示）。
func clipForEmbedding(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= memEmbedTextLimit {
		return s
	}
	r := []rune(s)
	return string(r[:memEmbedTextLimit])
}

// ======================== 混合打分工具 ========================

// HybridScore 计算综合分与是否命中（向量分 / 关键词分两路）。
//   vecScore   向量余弦相似度（0~1）
//   kwScore    关键词命中分（已归一化 0~1）
//   kwPassed   关键词命中是否达到覆盖率门槛
//
// 导出供其他 scope（tools 等）复用同一套混合打分口径。
func HybridScore(vecScore, kwScore float64, kwPassed bool) (float64, bool) {
	if vecScore < 0 {
		vecScore = 0
	}
	if vecScore > 1 {
		vecScore = 1
	}
	if kwScore < 0 {
		kwScore = 0
	}
	if kwScore > 1 {
		kwScore = 1
	}
	score := memVectorWeight*vecScore + memKeywordWeight*kwScore
	// 两路任一达标即召回：向量语义相近 or 关键词覆盖达标
	hit := vecScore >= memVectorThreshold || kwPassed
	return score, hit
}

// KeywordScoreForText 关键词命中打分：返回 (归一化分 0~1, 是否达到覆盖率门槛)。
// 导出供其他 scope（tools 等）复用同一套关键词打分口径。
func KeywordScoreForText(text string, keywords []string) (float64, bool) {
	if len(keywords) == 0 {
		return 0, false
	}
	text = strings.ToLower(text)
	hits := 0
	raw := 0
	for _, kw := range keywords {
		if !strings.Contains(text, kw) {
			continue
		}
		hits++
		raw += utf8.RuneCountInString(kw) * 2
		cnt := strings.Count(text, kw)
		if cnt > 5 {
			cnt = 5
		}
		raw += cnt
	}
	if hits == 0 {
		return 0, false
	}
	// 覆盖率：命中数 / 总关键词数
	coverage := float64(hits) / float64(len(keywords))
	// 命中强度：raw 分做饱和归一（raw >= 20 视为满分）
	strength := float64(raw) / 20.0
	if strength > 1 {
		strength = 1
	}
	score := 0.5*coverage + 0.5*strength
	return score, hits >= minKeywordHits(len(keywords))
}

// minKeywordHits 计算关键词覆盖率门槛（至少命中一半，向上取整；单关键词时命中 1 个即可）。
func minKeywordHits(total int) int {
	if total <= 1 {
		return total
	}
	n := (total + 1) / 2
	if n < 2 {
		n = 2
	}
	return n
}

// queryVector 计算查询向量（不可用时返回 nil，调用方据此降级为纯关键词）。
func queryVector(query string) []float64 {
	v := GetEmbeddingEngine().Embed(query)
	if len(v) == 0 {
		return nil
	}
	return v
}

// ======================== 对话消息混合检索 ========================

// SearchChatMessagesHybrid 对话消息（chat_messages）混合语义检索。
// 向量语义 + 关键词过滤；BGE 不可用时自动降级为纯关键词。
// excludeMsgID > 0 时排除指定消息（scope=chat 排除当前用户输入）。
func SearchChatMessagesHybrid(query string, limit int, excludeMsgID int64) []dao.ChatMessageHit {
	if limit <= 0 {
		limit = 8
	}
	// 候选有上限（关键词预筛 + 近期补充），避免全表读取 + 全量向量化导致搜索卡死
	all := dao.ListChatMessagesCandidates(dao.SplitKeywords(query), dao.DefaultCandidateLimit, excludeMsgID)
	if len(all) == 0 {
		return []dao.ChatMessageHit{}
	}

	keywords := dao.SplitKeywords(query)
	qVec := queryVector(query)

	// 纯关键词降级（BGE 不可用，且有关键词）
	if len(qVec) == 0 {
		return chatKeywordOnly(all, keywords, limit)
	}

	// 向量化候选文本（缓存命中优先）
	keys := make([]string, len(all))
	texts := make([]string, len(all))
	for i, m := range all {
		keys[i] = fmt.Sprintf("chat:%d", m.MessageID)
		texts[i] = clipForEmbedding(m.Content)
	}
	vecs := embedTextsCached(keys, texts)

	type scored struct {
		msg   dao.ChatMessageHit
		score float64
	}
	results := make([]scored, 0)
	for i, m := range all {
		var vecScore float64
		if i < len(vecs) && len(vecs[i]) > 0 {
			vecScore = CosineSimilarity(qVec, vecs[i])
		}
		kwScore, kwPassed := KeywordScoreForText(m.Content, keywords)
		score, hit := HybridScore(vecScore, kwScore, kwPassed)
		if !hit {
			continue
		}
		// Score 字段沿用整数（10~100），便于上层展示「相关度」
		m.Score = int(score * 100)
		results = append(results, scored{msg: m, score: score})
	}

	if len(results) == 0 {
		return []dao.ChatMessageHit{}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].msg.MessageID > results[j].msg.MessageID
	})
	if len(results) > limit {
		results = results[:limit]
	}
	out := make([]dao.ChatMessageHit, 0, len(results))
	for _, r := range results {
		out = append(out, r.msg)
	}
	return out
}

// chatKeywordOnly 纯关键词检索（BGE 不可用降级路径）
func chatKeywordOnly(all []dao.ChatMessageHit, keywords []string, limit int) []dao.ChatMessageHit {
	if len(keywords) == 0 {
		return []dao.ChatMessageHit{}
	}
	required := minKeywordHits(len(keywords))
	matched := make([]dao.ChatMessageHit, 0)
	for i := range all {
		text := strings.ToLower(all[i].Content)
		hits := 0
		score := 0
		for _, kw := range keywords {
			if !strings.Contains(text, kw) {
				continue
			}
			hits++
			score += utf8.RuneCountInString(kw) * 2
			cnt := strings.Count(text, kw)
			if cnt > 5 {
				cnt = 5
			}
			score += cnt
		}
		if hits >= required {
			all[i].Score = score
			matched = append(matched, all[i])
		}
	}
	if len(matched) == 0 {
		return []dao.ChatMessageHit{}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Score != matched[j].Score {
			return matched[i].Score > matched[j].Score
		}
		return matched[i].MessageID > matched[j].MessageID
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched
}

// ======================== 执行步骤混合检索 ========================

// stepSearchText 把执行步骤的可检索字段拼成一段文本（用于向量化与关键词打分）。
func stepSearchText(s dao.StepHit) string {
	parts := []string{
		s.Content, s.ToolName, s.ToolArgs, s.Result, s.Error,
		s.ResultSummary, s.ResultKeywords, s.ResultFiles,
	}
	return strings.Join(parts, " ")
}

// SearchExecutionLogsHybrid 执行步骤（execution_logs）混合语义检索。
// 向量语义 + 关键词过滤；BGE 不可用时自动降级为纯关键词。
func SearchExecutionLogsHybrid(query string, limit int, excludeMsgID int64) []dao.StepHit {
	if limit <= 0 {
		limit = 8
	}
	// 候选有上限（关键词预筛 + 近期补充），避免全表读取 + 全量向量化导致搜索卡死
	all := dao.ListExecutionLogsCandidates(dao.SplitKeywords(query), dao.DefaultCandidateLimit, excludeMsgID)
	if len(all) == 0 {
		return []dao.StepHit{}
	}

	keywords := dao.SplitKeywords(query)
	qVec := queryVector(query)

	if len(qVec) == 0 {
		return stepsKeywordOnly(all, keywords, limit)
	}

	keys := make([]string, len(all))
	texts := make([]string, len(all))
	for i, s := range all {
		keys[i] = fmt.Sprintf("step:%d", s.ID)
		texts[i] = clipForEmbedding(stepSearchText(s))
	}
	vecs := embedTextsCached(keys, texts)

	type scored struct {
		step  dao.StepHit
		score float64
	}
	results := make([]scored, 0)
	for i, s := range all {
		var vecScore float64
		if i < len(vecs) && len(vecs[i]) > 0 {
			vecScore = CosineSimilarity(qVec, vecs[i])
		}
		kwScore, kwPassed := KeywordScoreForText(stepSearchText(s), keywords)
		score, hit := HybridScore(vecScore, kwScore, kwPassed)
		if !hit {
			continue
		}
		s.Score = int(score * 100)
		results = append(results, scored{step: s, score: score})
	}

	if len(results) == 0 {
		return []dao.StepHit{}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].step.ID > results[j].step.ID
	})
	if len(results) > limit {
		results = results[:limit]
	}
	out := make([]dao.StepHit, 0, len(results))
	for _, r := range results {
		out = append(out, r.step)
	}
	return out
}

// stepsKeywordOnly 纯关键词检索（BGE 不可用降级路径）
func stepsKeywordOnly(all []dao.StepHit, keywords []string, limit int) []dao.StepHit {
	if len(keywords) == 0 {
		return []dao.StepHit{}
	}
	required := minKeywordHits(len(keywords))
	matched := make([]dao.StepHit, 0)
	for i := range all {
		text := strings.ToLower(stepSearchText(all[i]))
		hits := 0
		score := 0
		for _, kw := range keywords {
			if !strings.Contains(text, kw) {
				continue
			}
			hits++
			score += utf8.RuneCountInString(kw) * 2
			cnt := strings.Count(text, kw)
			if cnt > 5 {
				cnt = 5
			}
			score += cnt
		}
		if hits >= required {
			all[i].Score = score
			matched = append(matched, all[i])
		}
	}
	if len(matched) == 0 {
		return []dao.StepHit{}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Score != matched[j].Score {
			return matched[i].Score > matched[j].Score
		}
		return matched[i].ID > matched[j].ID
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched
}

// ======================== 服务器混合检索 ========================

// ServerHit 服务器混合检索命中项（带相关度分）
type ServerHit struct {
	Server dao.Server
	Score  float64
}

// SearchServersHybrid 服务器混合语义检索（向量 + 关键词）。
func SearchServersHybrid(query string, limit int) ([]ServerHit, error) {
	servers, err := dao.ListServers()
	if err != nil {
		return nil, err
	}
	if len(servers) == 0 {
		return []ServerHit{}, nil
	}
	if limit <= 0 {
		limit = 8
	}

	keywords := dao.SplitKeywords(query)
	qVec := queryVector(query)

	serverText := func(s dao.Server) string {
		desc := ""
		if v, ok := s.Description.(string); ok {
			desc = v
		}
		return strings.Join([]string{s.Name, s.Host, desc, "服务器", "server"}, " ")
	}

	// 纯关键词降级
	if len(qVec) == 0 {
		return serversKeywordOnly(servers, keywords, limit), nil
	}

	keys := make([]string, len(servers))
	texts := make([]string, len(servers))
	for i, s := range servers {
		keys[i] = fmt.Sprintf("server:%d", s.ID)
		texts[i] = clipForEmbedding(serverText(s))
	}
	vecs := embedTextsCached(keys, texts)

	hits := make([]ServerHit, 0)
	for i, s := range servers {
		var vecScore float64
		if i < len(vecs) && len(vecs[i]) > 0 {
			vecScore = CosineSimilarity(qVec, vecs[i])
		}
		kwScore, kwPassed := KeywordScoreForText(serverText(s), keywords)
		score, hit := HybridScore(vecScore, kwScore, kwPassed)
		if !hit {
			continue
		}
		hits = append(hits, ServerHit{Server: s, Score: score})
	}
	if len(hits) == 0 {
		return []ServerHit{}, nil
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Server.Name < hits[j].Server.Name
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// serversKeywordOnly 纯关键词检索（BGE 不可用降级路径）
func serversKeywordOnly(servers []dao.Server, keywords []string, limit int) []ServerHit {
	if len(keywords) == 0 {
		return []ServerHit{}
	}
	out := make([]ServerHit, 0)
	for _, s := range servers {
		desc := ""
		if v, ok := s.Description.(string); ok {
			desc = v
		}
		text := strings.ToLower(s.Name + " " + s.Host + " " + desc)
		matched := false
		for _, kw := range keywords {
			if strings.Contains(text, kw) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		out = append(out, ServerHit{Server: s, Score: 0})
		if len(out) >= limit {
			break
		}
	}
	return out
}