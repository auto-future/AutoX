package dao

import (
	"database/sql"
	"fmt"
	"strings"
)

// ==================== 项目管理：基础信息 ====================

// ProjectInfo 项目基础信息
type ProjectInfo struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Code        string `json:"code"`
	Path        any    `json:"path"`
	RepoURL     any    `json:"repoUrl"`
	Owner       any    `json:"owner"`
	TechStack   any    `json:"techStack"`
	Status      string `json:"status"`
	Description any    `json:"description"`
	Tags        any    `json:"tags"`
	UserID      string `json:"userId"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// ProjectInfoParams 创建/更新项目参数
type ProjectInfoParams struct {
	Name        string
	Code        string
	Path        string
	RepoURL     string
	Owner       string
	TechStack   string
	Status      string
	Description string
	Tags        string
	UserID      string
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// CreateProjectInfo 创建项目基础信息，返回自增 ID
func CreateProjectInfo(p ProjectInfoParams) (int64, error) {
	d := dbGet()
	if p.Status == "" {
		p.Status = "active"
	}
	if p.UserID == "" {
		p.UserID = "default"
	}
	res, err := d.Exec(`INSERT INTO project_info
		(name, code, path, repo_url, owner, tech_stack, status, description, tags, user_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.Code, nullIfEmpty(p.Path), nullIfEmpty(p.RepoURL), nullIfEmpty(p.Owner),
		nullIfEmpty(p.TechStack), p.Status, nullIfEmpty(p.Description), nullIfEmpty(p.Tags), p.UserID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetProjectInfoByName 按名称或编码查找项目（用于 upsert 去重）
func GetProjectInfoByName(name, code string) (*ProjectInfo, error) {
	d := dbGet()
	var row ProjectInfo
	var path, repoURL, owner, techStack, desc, tags sql.NullString
	query := `SELECT id, name, code, path, repo_url, owner, tech_stack, status, description, tags, user_id, created_at, updated_at
		FROM project_info WHERE name = ?`
	args := []any{name}
	if strings.TrimSpace(code) != "" {
		query = `SELECT id, name, code, path, repo_url, owner, tech_stack, status, description, tags, user_id, created_at, updated_at
			FROM project_info WHERE name = ? OR code = ? ORDER BY id LIMIT 1`
		args = append(args, code)
	}
	err := d.QueryRow(query, args...).Scan(&row.ID, &row.Name, &row.Code, &path, &repoURL, &owner,
		&techStack, &row.Status, &desc, &tags, &row.UserID, &row.CreatedAt, &row.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.Path = nullStr(path)
	row.RepoURL = nullStr(repoURL)
	row.Owner = nullStr(owner)
	row.TechStack = nullStr(techStack)
	row.Description = nullStr(desc)
	row.Tags = nullStr(tags)
	return &row, nil
}

// GetProjectInfo 按 ID 查找项目
func GetProjectInfo(id int64) (*ProjectInfo, error) {
	d := dbGet()
	var row ProjectInfo
	var path, repoURL, owner, techStack, desc, tags sql.NullString
	err := d.QueryRow(`SELECT id, name, code, path, repo_url, owner, tech_stack, status, description, tags, user_id, created_at, updated_at
		FROM project_info WHERE id = ?`, id).Scan(&row.ID, &row.Name, &row.Code, &path, &repoURL, &owner,
		&techStack, &row.Status, &desc, &tags, &row.UserID, &row.CreatedAt, &row.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.Path = nullStr(path)
	row.RepoURL = nullStr(repoURL)
	row.Owner = nullStr(owner)
	row.TechStack = nullStr(techStack)
	row.Description = nullStr(desc)
	row.Tags = nullStr(tags)
	return &row, nil
}

// UpdateProjectInfo 更新项目（仅更新非空字段）
func UpdateProjectInfo(id int64, p ProjectInfoParams) error {
	d := dbGet()
	sets := []string{"updated_at = datetime('now')"}
	args := []any{}
	addStr := func(col, val string) {
		if strings.TrimSpace(val) != "" {
			sets = append(sets, col+" = ?")
			args = append(args, val)
		}
	}
	addStr("name", p.Name)
	addStr("code", p.Code)
	addStr("path", p.Path)
	addStr("repo_url", p.RepoURL)
	addStr("owner", p.Owner)
	addStr("tech_stack", p.TechStack)
	addStr("status", p.Status)
	addStr("description", p.Description)
	addStr("tags", p.Tags)
	args = append(args, id)
	_, err := d.Exec(fmt.Sprintf("UPDATE project_info SET %s WHERE id = ?", strings.Join(sets, ", ")), args...)
	return err
}

// ProjectInfoQuery 项目查询条件
type ProjectInfoQuery struct {
	Keyword string // 关键词（name/code/description/tags/tech_stack 模糊匹配）
	Status  string // 状态精确匹配
	Limit   int
	Offset  int
}

// QueryProjectInfos 查询项目列表
func QueryProjectInfos(q ProjectInfoQuery) ([]ProjectInfo, int, error) {
	d := dbGet()
	conds := []string{"1=1"}
	args := []any{}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		like := "%" + kw + "%"
		conds = append(conds, "(name LIKE ? OR code LIKE ? OR description LIKE ? OR tags LIKE ? OR tech_stack LIKE ? OR owner LIKE ?)")
		args = append(args, like, like, like, like, like, like)
	}
	if s := strings.TrimSpace(q.Status); s != "" {
		conds = append(conds, "status = ?")
		args = append(args, s)
	}
	where := strings.Join(conds, " AND ")

	var total int
	if err := d.QueryRow("SELECT COUNT(*) FROM project_info WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := d.Query(`SELECT id, name, code, path, repo_url, owner, tech_stack, status, description, tags, user_id, created_at, updated_at
		FROM project_info WHERE `+where+` ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []ProjectInfo{}
	for rows.Next() {
		var row ProjectInfo
		var path, repoURL, owner, techStack, desc, tags sql.NullString
		if err := rows.Scan(&row.ID, &row.Name, &row.Code, &path, &repoURL, &owner,
			&techStack, &row.Status, &desc, &tags, &row.UserID, &row.CreatedAt, &row.UpdatedAt); err != nil {
			return nil, 0, err
		}
		row.Path = nullStr(path)
		row.RepoURL = nullStr(repoURL)
		row.Owner = nullStr(owner)
		row.TechStack = nullStr(techStack)
		row.Description = nullStr(desc)
		row.Tags = nullStr(tags)
		out = append(out, row)
	}
	return out, total, rows.Err()
}

// ==================== 项目管理：变更记录 ====================

// ProjectChange 项目变更记录
type ProjectChange struct {
	ID           int64  `json:"id"`
	ProjectID    int64  `json:"projectId"`
	ProjectName  string `json:"projectName"`
	ChangeType   string `json:"changeType"`
	Title        string `json:"title"`
	Description  any    `json:"description"`
	Author       any    `json:"author"`
	Impact       any    `json:"impact"`
	Version      any    `json:"version"`
	RelatedFiles any    `json:"relatedFiles"`
	Tags         any    `json:"tags"`
	UserID       string `json:"userId"`
	CreatedAt    string `json:"createdAt"`
	Score        int    `json:"score"` // 检索相关度（仅混合检索时填充）
}

// ProjectChangeParams 创建变更记录参数
type ProjectChangeParams struct {
	ProjectID    int64
	ChangeType   string
	Title        string
	Description  string
	Author       string
	Impact       string
	Version      string
	RelatedFiles string
	Tags         string
	UserID       string
}

// CreateProjectChange 创建变更记录，返回自增 ID
func CreateProjectChange(p ProjectChangeParams) (int64, error) {
	d := dbGet()
	if p.ChangeType == "" {
		p.ChangeType = "feature"
	}
	if p.UserID == "" {
		p.UserID = "default"
	}
	res, err := d.Exec(`INSERT INTO project_changes
		(project_id, change_type, title, description, author, impact, version, related_files, tags, user_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ProjectID, p.ChangeType, p.Title, nullIfEmpty(p.Description), nullIfEmpty(p.Author),
		nullIfEmpty(p.Impact), nullIfEmpty(p.Version), nullIfEmpty(p.RelatedFiles), nullIfEmpty(p.Tags), p.UserID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListProjectChanges 按项目列出变更记录（projectID=0 表示全部）
func ListProjectChanges(projectID int64, limit, offset int) ([]ProjectChange, int, error) {
	d := dbGet()
	where := "1=1"
	args := []any{}
	if projectID > 0 {
		where = "c.project_id = ?"
		args = append(args, projectID)
	}
	var total int
	if err := d.QueryRow("SELECT COUNT(*) FROM project_changes c WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := d.Query(`SELECT c.id, c.project_id, COALESCE(p.name,''), c.change_type, c.title, c.description,
		c.author, c.impact, c.version, c.related_files, c.tags, c.user_id, c.created_at
		FROM project_changes c LEFT JOIN project_info p ON p.id = c.project_id
		WHERE `+where+` ORDER BY c.created_at DESC, c.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, err := scanProjectChanges(rows)
	return out, total, err
}

// ProjectChangeHit 变更记录检索候选/命中
type ProjectChangeHit struct {
	ProjectChange
}

// ListProjectChangesCandidates 混合检索候选集：关键词预筛（name/title/description/tags 等 LIKE）+ 近期补充。
// keywords 为空时仅取近期记录。最多返回 limit 条，避免全表向量化。
func ListProjectChangesCandidates(keywords []string, limit int, projectID int64) []ProjectChangeHit {
	d := dbGet()
	if limit <= 0 {
		limit = DefaultCandidateLimit
	}
	conds := []string{}
	args := []any{}
	if projectID > 0 {
		conds = append(conds, "c.project_id = ?")
		args = append(args, projectID)
	}
	kwConds := []string{}
	for _, kw := range keywords {
		kw = strings.TrimSpace(kw)
		if kw == "" {
			continue
		}
		like := "%" + kw + "%"
		kwConds = append(kwConds, "(c.title LIKE ? OR c.description LIKE ? OR c.tags LIKE ? OR c.related_files LIKE ? OR c.impact LIKE ? OR p.name LIKE ?)")
		args = append(args, like, like, like, like, like, like)
	}
	baseConds := append([]string{}, conds...)
	if len(kwConds) > 0 {
		baseConds = append(baseConds, "("+strings.Join(kwConds, " OR ")+")")
	}
	where := "1=1"
	if len(baseConds) > 0 {
		where = strings.Join(baseConds, " AND ")
	}

	rows, err := d.Query(`SELECT c.id, c.project_id, COALESCE(p.name,''), c.change_type, c.title, c.description,
		c.author, c.impact, c.version, c.related_files, c.tags, c.user_id, c.created_at
		FROM project_changes c LEFT JOIN project_info p ON p.id = c.project_id
		WHERE `+where+` ORDER BY c.created_at DESC, c.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	hits, _ := scanProjectChanges(rows)
	out := make([]ProjectChangeHit, 0, len(hits))
	for _, h := range hits {
		out = append(out, ProjectChangeHit{ProjectChange: h})
	}

	// 关键词预筛少于 limit 时，用近期记录补足候选（保证语义召回不受关键词限制影响）
	if len(out) < limit {
		exclude := make(map[int64]bool, len(out))
		for _, h := range out {
			exclude[h.ID] = true
		}
		recent := recentProjectChanges(limit-len(out), projectID, exclude)
		out = append(out, recent...)
	}
	return out
}

// recentProjectChanges 取近期变更记录作为候选补充。
func recentProjectChanges(limit int, projectID int64, exclude map[int64]bool) []ProjectChangeHit {
	if limit <= 0 {
		return nil
	}
	d := dbGet()
	where := "1=1"
	args := []any{}
	if projectID > 0 {
		where = "c.project_id = ?"
		args = append(args, projectID)
	}
	rows, err := d.Query(`SELECT c.id, c.project_id, COALESCE(p.name,''), c.change_type, c.title, c.description,
		c.author, c.impact, c.version, c.related_files, c.tags, c.user_id, c.created_at
		FROM project_changes c LEFT JOIN project_info p ON p.id = c.project_id
		WHERE `+where+` ORDER BY c.created_at DESC, c.id DESC LIMIT ?`, append(args, limit+len(exclude))...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	hits, _ := scanProjectChanges(rows)
	out := make([]ProjectChangeHit, 0, limit)
	for _, h := range hits {
		if exclude[h.ID] {
			continue
		}
		out = append(out, ProjectChangeHit{ProjectChange: h})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// scanProjectChanges 将 ResultSet 扫描为 ProjectChange 列表。
func scanProjectChanges(rows *sql.Rows) ([]ProjectChange, error) {
	out := []ProjectChange{}
	for rows.Next() {
		var c ProjectChange
		var desc, author, impact, version, related, tags sql.NullString
		if err := rows.Scan(&c.ID, &c.ProjectID, &c.ProjectName, &c.ChangeType, &c.Title, &desc,
			&author, &impact, &version, &related, &tags, &c.UserID, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.Description = nullStr(desc)
		c.Author = nullStr(author)
		c.Impact = nullStr(impact)
		c.Version = nullStr(version)
		c.RelatedFiles = nullStr(related)
		c.Tags = nullStr(tags)
		out = append(out, c)
	}
	return out, rows.Err()
}
