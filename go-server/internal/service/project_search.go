package service

import (
	"fmt"
	"sort"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
)

// ======================== 项目变更记录混合检索（向量 + 关键词） ========================
//
// 复用 searchMemory 统一的混合打分口径：
//   综合分 = 0.6 * 向量余弦相似度 + 0.4 * 关键词命中分
//   召回门槛：向量分 >= 阈值 或 关键词覆盖率达标（任一即召回）
// BGE 不可用时自动降级为纯关键词检索，保证功能不中断。

// projectChangeSearchText 拼接变更记录的可检索字段（用于向量化与关键词打分）。
func projectChangeSearchText(c dao.ProjectChange) string {
	parts := []string{
		c.ProjectName, c.ChangeType, c.Title,
		anyStr(c.Description), anyStr(c.Tags), anyStr(c.Impact),
		anyStr(c.RelatedFiles), anyStr(c.Version), anyStr(c.Author),
	}
	return strings.Join(parts, " ")
}

// anyStr 把 any（可能是 string/nil）转为字符串。
func anyStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

// SearchProjectChangesHybrid 项目变更记录混合语义检索。
// projectID > 0 时限定在某项目内检索；limit <= 0 时默认 10 条。
func SearchProjectChangesHybrid(query string, limit int, projectID int64) []dao.ProjectChangeHit {
	if limit <= 0 {
		limit = 10
	}
	keywords := dao.SplitKeywords(query)
	all := dao.ListProjectChangesCandidates(keywords, dao.DefaultCandidateLimit, projectID)
	if len(all) == 0 {
		return nil
	}

	qVec := queryVector(query)

	// 纯关键词降级（BGE 不可用）
	if len(qVec) == 0 {
		return projectChangesKeywordOnly(all, keywords, limit)
	}

	// 候选文本向量化（缓存命中优先）
	keys := make([]string, len(all))
	texts := make([]string, len(all))
	for i, c := range all {
		keys[i] = fmt.Sprintf("pchange:%d", c.ID)
		texts[i] = clipForEmbedding(projectChangeSearchText(c.ProjectChange))
	}
	vecs := embedTextsCached(keys, texts)

	type scored struct {
		hit   dao.ProjectChangeHit
		score float64
	}
	results := make([]scored, 0, len(all))
	for i, c := range all {
		var vecScore float64
		if i < len(vecs) && len(vecs[i]) > 0 {
			vecScore = CosineSimilarity(qVec, vecs[i])
		}
		kwScore, kwPassed := KeywordScoreForText(projectChangeSearchText(c.ProjectChange), keywords)
		score, hit := HybridScore(vecScore, kwScore, kwPassed)
		if !hit {
			continue
		}
		c.Score = int(score * 100)
		results = append(results, scored{hit: c, score: score})
	}

	if len(results) == 0 {
		return nil
	}

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].hit.ID > results[j].hit.ID
	})
	if len(results) > limit {
		results = results[:limit]
	}
	out := make([]dao.ProjectChangeHit, 0, len(results))
	for _, r := range results {
		out = append(out, r.hit)
	}
	return out
}

// projectChangesKeywordOnly 纯关键词检索（BGE 不可用降级路径）。
func projectChangesKeywordOnly(all []dao.ProjectChangeHit, keywords []string, limit int) []dao.ProjectChangeHit {
	if len(keywords) == 0 {
		// 无关键词时退化为按时间倒序返回前 limit 条
		if len(all) > limit {
			all = all[:limit]
		}
		return all
	}
	required := minKeywordHits(len(keywords))
	matched := make([]dao.ProjectChangeHit, 0)
	for i := range all {
		text := strings.ToLower(projectChangeSearchText(all[i].ProjectChange))
		hits := 0
		score := 0
		for _, kw := range keywords {
			if !strings.Contains(text, kw) {
				continue
			}
			hits++
			score += len([]rune(kw)) * 2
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
		return nil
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
