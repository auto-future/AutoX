package service

import (
	"fmt"
	"strings"
	"sync"

	"github.com/AutoX/go-server/internal/dao"
)

// DbConnEmbedding 数据库连接语义向量缓存项
type DbConnEmbedding struct {
	Conn      dao.DbConnection
	Embedding []float64
}

// DbConnEmbeddingStore 数据库连接向量缓存
type DbConnEmbeddingStore struct {
	mu         sync.Mutex
	embeddings []DbConnEmbedding
	dirty      bool
}

var dbConnStore = &DbConnEmbeddingStore{dirty: true}

// GetDbConnEmbeddingStore 获取数据库连接向量缓存单例
func GetDbConnEmbeddingStore() *DbConnEmbeddingStore {
	return dbConnStore
}

// Invalidate 标记缓存失效
func (s *DbConnEmbeddingStore) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirty = true
}

// GetEmbeddings 获取数据库连接向量缓存
func (s *DbConnEmbeddingStore) GetEmbeddings() []DbConnEmbedding {
	return s.getOrBuild()
}

func (s *DbConnEmbeddingStore) getOrBuild() []DbConnEmbedding {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty && len(s.embeddings) > 0 {
		return s.embeddings
	}
	conns, err := dao.ListDbConnections("")
	if err != nil {
		fmt.Printf("[DB Embedding] load failed: %v\n", err)
		return s.embeddings
	}
	if len(conns) == 0 {
		s.embeddings = []DbConnEmbedding{}
		s.dirty = false
		return s.embeddings
	}
	texts := make([]string, len(conns))
	for i, c := range conns {
		// 构建更丰富的语义文本，提高中英文混合查询的匹配效果
		parts := []string{}
		if c.Name != "" {
			parts = append(parts, c.Name)
		}
		if c.Type != "" {
			parts = append(parts, c.Type)
		}
		if c.Host != "" {
			parts = append(parts, c.Host)
		}
		if c.Database != "" {
			parts = append(parts, c.Database)
		}
		if c.Username != "" {
			parts = append(parts, c.Username)
		}
		if c.Schema != "" {
			parts = append(parts, c.Schema)
		}
		if c.Description != "" {
			parts = append(parts, c.Description)
		}
		// 补充固定标签，提高泛化匹配（"数据库连接"等通用词）
		parts = append(parts, "数据库连接", "database connection")
		texts[i] = strings.Join(parts, " ")
	}
	vecs := GetEmbeddingEngine().EmbedBatch(texts)
	result := make([]DbConnEmbedding, 0, len(conns))
	for i, c := range conns {
		var emb []float64
		if i < len(vecs) {
			emb = vecs[i]
		}
		result = append(result, DbConnEmbedding{Conn: c, Embedding: emb})
	}
	s.embeddings = result
	s.dirty = false
	return result
}
