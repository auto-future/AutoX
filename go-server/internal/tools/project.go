package tools

import (
	"fmt"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== 项目管理工具集 ========================
//
// 四个工具：
//   save_project          项目基础信息存储（按 name/code upsert）
//   query_projects        项目基础信息查询
//   save_project_change   项目变更记录存储
//   search_project_changes 项目变更记录混合检索（向量语义 + 关键词）

func init() {
	RegisterMcpTool("projects", "save_project",
		"存储/更新项目基础信息。按 name（可选 code）判断是否已存在：存在则更新，不存在则新建。"+
			"用于登记项目的名称、编码、路径、仓库地址、负责人、技术栈、状态、描述与标签等。",
		handleSaveProject)

	RegisterMcpTool("projects", "query_projects",
		"查询项目基础信息列表。支持关键词（名称/编码/描述/标签/技术栈/负责人模糊匹配）与状态过滤、分页。",
		handleQueryProjects)

	RegisterMcpTool("projects", "save_project_change",
		"存储项目变更记录。记录某项目的变更类型、标题、描述、作者、影响、版本、相关文件与标签。"+
			"project_id 可通过 query_projects 查询获得。",
		handleSaveProjectChange)

	RegisterMcpTool("projects", "search_project_changes",
		"项目变更记录混合检索（向量语义 + 关键词融合）。用自然语言描述查询变更历史（如：'登录鉴权相关的改动'），"+
			"返回相关度排序的变更记录。可选 project_id 限定单个项目；BGE 不可用时自动降级为关键词检索。",
		handleSearchProjectChanges)
}

// ---------- save_project ----------

type SaveProjectInput struct {
	Name        string `json:"name" jsonschema:"项目名称（必填，用于去重）"`
	Code        string `json:"code,omitempty" jsonschema:"项目编码/标识（选填，用于去重）"`
	Path        string `json:"path,omitempty" jsonschema:"项目本地路径（选填）"`
	RepoURL     string `json:"repo_url,omitempty" jsonschema:"代码仓库地址（选填）"`
	Owner       string `json:"owner,omitempty" jsonschema:"负责人（选填）"`
	TechStack   string `json:"tech_stack,omitempty" jsonschema:"技术栈，如 Go/React/SQLite（选填）"`
	Status      string `json:"status,omitempty" jsonschema:"状态：active/archived/paused 等（选填，默认 active）"`
	Description string `json:"description,omitempty" jsonschema:"项目描述（选填）"`
	Tags        string `json:"tags,omitempty" jsonschema:"标签，逗号分隔（选填）"`
}

func handleSaveProject(in SaveProjectInput) (string, error) {
	if strings.TrimSpace(in.Name) == "" {
		return "缺少必填参数: name（项目名称）", nil
	}
	p := dao.ProjectInfoParams{
		Name: in.Name, Code: in.Code, Path: in.Path, RepoURL: in.RepoURL,
		Owner: in.Owner, TechStack: in.TechStack, Status: in.Status,
		Description: in.Description, Tags: in.Tags,
	}
	existing, err := dao.GetProjectInfoByName(in.Name, in.Code)
	if err != nil {
		return fmt.Sprintf("查询项目失败: %v", err), nil
	}
	if existing != nil {
		if err := dao.UpdateProjectInfo(existing.ID, p); err != nil {
			return fmt.Sprintf("更新项目失败: %v", err), nil
		}
		return fmt.Sprintf("✅ 已更新项目 [ID %d] %s", existing.ID, in.Name), nil
	}
	id, err := dao.CreateProjectInfo(p)
	if err != nil {
		return fmt.Sprintf("创建项目失败: %v", err), nil
	}
	return fmt.Sprintf("✅ 已创建项目 [ID %d] %s", id, in.Name), nil
}

// ---------- query_projects ----------

type QueryProjectsInput struct {
	Keyword string `json:"keyword,omitempty" jsonschema:"关键词（名称/编码/描述/标签/技术栈/负责人 模糊匹配，选填）"`
	Status  string `json:"status,omitempty" jsonschema:"状态过滤（精确匹配，选填）"`
	Limit   int    `json:"limit,omitempty" jsonschema:"每页条数（默认 20）"`
	Offset  int    `json:"offset,omitempty" jsonschema:"分页偏移（默认 0）"`
}

func handleQueryProjects(in QueryProjectsInput) (string, error) {
	items, total, err := dao.QueryProjectInfos(dao.ProjectInfoQuery{
		Keyword: in.Keyword, Status: in.Status, Limit: in.Limit, Offset: in.Offset,
	})
	if err != nil {
		return fmt.Sprintf("查询项目失败: %v", err), nil
	}
	if total == 0 {
		return "未找到匹配的项目。", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "共 %d 个项目（本次返回 %d 条）：\n", total, len(items))
	for _, p := range items {
		fmt.Fprintf(&b, "\n[ID %d] %s", p.ID, p.Name)
		if p.Code != "" {
			fmt.Fprintf(&b, " (%s)", p.Code)
		}
		fmt.Fprintf(&b, "  状态: %s", p.Status)
		b.WriteString("\n")
		if s := anyStr(p.Owner); s != "" {
			fmt.Fprintf(&b, "  负责人: %s\n", s)
		}
		if s := anyStr(p.TechStack); s != "" {
			fmt.Fprintf(&b, "  技术栈: %s\n", s)
		}
		if s := anyStr(p.Path); s != "" {
			fmt.Fprintf(&b, "  路径: %s\n", s)
		}
		if s := anyStr(p.RepoURL); s != "" {
			fmt.Fprintf(&b, "  仓库: %s\n", s)
		}
		if s := anyStr(p.Tags); s != "" {
			fmt.Fprintf(&b, "  标签: %s\n", s)
		}
		if s := anyStr(p.Description); s != "" {
			fmt.Fprintf(&b, "  描述: %s\n", s)
		}
	}
	return b.String(), nil
}

// anyStr 把 any（string/nil 等）转为字符串。
func anyStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

// ---------- save_project_change ----------

type SaveProjectChangeInput struct {
	ProjectID    int64  `json:"project_id" jsonschema:"所属项目 ID（必填，可通过 query_projects 查询获得）"`
	ChangeType   string `json:"change_type,omitempty" jsonschema:"变更类型：feature/bugfix/refactor/docs/config 等（默认 feature）"`
	Title        string `json:"title" jsonschema:"变更标题（必填）"`
	Description  string `json:"description,omitempty" jsonschema:"变更详细描述（选填）"`
	Author       string `json:"author,omitempty" jsonschema:"变更作者（选填）"`
	Impact       string `json:"impact,omitempty" jsonschema:"影响范围（选填）"`
	Version      string `json:"version,omitempty" jsonschema:"版本号（选填）"`
	RelatedFiles string `json:"related_files,omitempty" jsonschema:"相关文件，逗号分隔（选填）"`
	Tags         string `json:"tags,omitempty" jsonschema:"标签，逗号分隔（选填）"`
}

func handleSaveProjectChange(in SaveProjectChangeInput) (string, error) {
	if in.ProjectID <= 0 {
		return "缺少必填参数: project_id（所属项目 ID）。请先用 query_projects 查询项目。", nil
	}
	if strings.TrimSpace(in.Title) == "" {
		return "缺少必填参数: title（变更标题）", nil
	}
	proj, err := dao.GetProjectInfo(in.ProjectID)
	if err != nil {
		return fmt.Sprintf("查询项目失败: %v", err), nil
	}
	if proj == nil {
		return fmt.Sprintf("项目不存在: ID=%d。请检查 project_id 是否正确。", in.ProjectID), nil
	}
	id, err := dao.CreateProjectChange(dao.ProjectChangeParams{
		ProjectID: in.ProjectID, ChangeType: in.ChangeType, Title: in.Title,
		Description: in.Description, Author: in.Author, Impact: in.Impact,
		Version: in.Version, RelatedFiles: in.RelatedFiles, Tags: in.Tags,
	})
	if err != nil {
		return fmt.Sprintf("创建变更记录失败: %v", err), nil
	}
	return fmt.Sprintf("✅ 已记录变更 [ID %d] 项目「%s」- %s", id, proj.Name, in.Title), nil
}

// ---------- search_project_changes ----------

type SearchProjectChangesInput struct {
	Query     string `json:"query" jsonschema:"自然语言查询描述（必填），如：登录鉴权相关改动"`
	ProjectID int64  `json:"project_id,omitempty" jsonschema:"限定项目 ID（选填，0 或省略表示全部项目）"`
	Limit     int    `json:"limit,omitempty" jsonschema:"返回条数上限（默认 10）"`
}

func handleSearchProjectChanges(in SearchProjectChangesInput) (string, error) {
	if strings.TrimSpace(in.Query) == "" {
		return "缺少必填参数: query（查询描述）", nil
	}
	hits := service.SearchProjectChangesHybrid(in.Query, in.Limit, in.ProjectID)
	if len(hits) == 0 {
		return fmt.Sprintf("未找到与 %q 相关的变更记录。", in.Query), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "找到 %d 条与 %q 相关的变更记录：\n", len(hits), in.Query)
	for i, h := range hits {
		b.WriteString("\n")
		fmt.Fprintf(&b, "[%d] [ID %d] %s（相关度 %d）\n", i+1, h.ID, h.Title, h.Score)
		if h.ProjectName != "" {
			fmt.Fprintf(&b, "  项目: %s\n", h.ProjectName)
		}
		fmt.Fprintf(&b, "  类型: %s | 时间: %s\n", h.ChangeType, h.CreatedAt)
		if s := anyStr(h.Version); s != "" {
			fmt.Fprintf(&b, "  版本: %s\n", s)
		}
		if s := anyStr(h.Author); s != "" {
			fmt.Fprintf(&b, "  作者: %s\n", s)
		}
		if s := anyStr(h.Impact); s != "" {
			fmt.Fprintf(&b, "  影响: %s\n", s)
		}
		if s := anyStr(h.RelatedFiles); s != "" {
			fmt.Fprintf(&b, "  文件: %s\n", s)
		}
		if s := anyStr(h.Tags); s != "" {
			fmt.Fprintf(&b, "  标签: %s\n", s)
		}
		if s := anyStr(h.Description); s != "" {
			fmt.Fprintf(&b, "  描述: %s\n", s)
		}
	}
	return b.String(), nil
}
