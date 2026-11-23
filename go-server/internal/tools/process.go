package tools

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/AutoX/go-server/internal/dao"
	"github.com/AutoX/go-server/internal/service"
)

// ======================== Input Structs ========================

type ProjectProcessSaveInput struct {
	Name        string `json:"name" jsonschema:"项目名称"`
	Command     string `json:"command" jsonschema:"启动命令"`
	WorkDir     string `json:"workDir,omitempty" jsonschema:"工作目录"`
	Description string `json:"description,omitempty" jsonschema:"项目描述"`
}

type ProjectProcessListInput struct {
	Keyword string `json:"keyword,omitempty" jsonschema:"关键词过滤"`
}

type ProjectProcessByIdInput struct {
	Id   int    `json:"id,omitempty" jsonschema:"进程ID"`
	Name string `json:"name,omitempty" jsonschema:"进程名称（与id二选一）"`
}

// ======================== MCP 工具自注册 ========================

func init() {
	RegisterMcpTool("process", "project_process_save", "保存项目进程配置（名称/命令/工作目录），同名则更新", handleProcessSave)
	RegisterMcpTool("process", "project_process_list", "列出所有项目进程及其运行状态", handleProcessList)
	RegisterMcpTool("process", "project_process_start", "按 ID 或名称启动项目进程", handleProcessStart)
	RegisterMcpTool("process", "project_process_stop", "按 ID 或名称停止项目进程", handleProcessStop)
}

// ======================== 项目进程 typed MCP handlers ========================

func handleProcessSave(in ProjectProcessSaveInput) (string, error) {
	name := strings.TrimSpace(in.Name)
	command := strings.TrimSpace(in.Command)
	workDir := strings.TrimSpace(in.WorkDir)
	description := in.Description
	if name == "" {
		return "缺少必填参数: name（项目名称）", nil
	}
	if command == "" {
		return "缺少必填参数: command（启动命令）", nil
	}

	existing, err := dao.GetProjectProcessByName(name)
	if err != nil {
		return fmt.Sprintf("查询项目进程失败: %v", err), nil
	}
	if existing != nil {
		p, err := dao.UpdateProjectProcess(existing.ID, &name, &command, &workDir, &description)
		if err != nil {
			return fmt.Sprintf("更新项目进程失败: %v", err), nil
		}
		data, _ := json.MarshalIndent(map[string]any{"result": "updated", "process": p}, "", "  ")
		return string(data), nil
	}
	p, err := dao.CreateProjectProcess(name, command, workDir, description)
	if err != nil {
		return fmt.Sprintf("创建项目进程失败: %v", err), nil
	}
	data, _ := json.MarshalIndent(map[string]any{"result": "created", "process": p}, "", "  ")
	return string(data), nil
}

func handleProcessList(in ProjectProcessListInput) (string, error) {
	list, err := dao.ListProjectProcesses(in.Keyword)
	if err != nil {
		return fmt.Sprintf("列出项目进程失败: %v", err), nil
	}
	data, _ := json.MarshalIndent(map[string]any{"count": len(list), "processes": list}, "", "  ")
	return string(data), nil
}

func handleProcessStart(in ProjectProcessByIdInput) (string, error) {
	p, err := resolveProcessTyped(in)
	if err != nil {
		return err.Error(), nil
	}
	started, err := service.StartProjectProcess(p.ID)
	if err != nil {
		return fmt.Sprintf("启动进程失败: %v", err), nil
	}
	data, _ := json.MarshalIndent(map[string]any{"process": started}, "", "  ")
	return string(data), nil
}

func handleProcessStop(in ProjectProcessByIdInput) (string, error) {
	p, err := resolveProcessTyped(in)
	if err != nil {
		return err.Error(), nil
	}
	stopped, err := service.StopProjectProcess(p.ID)
	if err != nil {
		return fmt.Sprintf("停止进程失败: %v", err), nil
	}
	data, _ := json.MarshalIndent(map[string]any{"process": stopped}, "", "  ")
	return string(data), nil
}

// resolveProcessTyped 按 id 或 name 定位项目进程（typed 版）
func resolveProcessTyped(in ProjectProcessByIdInput) (*dao.ProjectProcess, error) {
	if in.Id > 0 {
		p, err := dao.GetProjectProcess(int64(in.Id))
		if err != nil {
			return nil, fmt.Errorf("查询项目进程失败: %v", err)
		}
		if p == nil {
			return nil, fmt.Errorf("项目进程不存在: id=%d", in.Id)
		}
		return p, nil
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("需要提供 id 或 name 定位项目进程")
	}
	p, err := dao.GetProjectProcessByName(name)
	if err != nil {
		return nil, fmt.Errorf("查询项目进程失败: %v", err)
	}
	if p == nil {
		return nil, fmt.Errorf("项目进程不存在: name=%s", name)
	}
	return p, nil
}
