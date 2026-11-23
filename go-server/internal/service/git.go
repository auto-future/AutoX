package service

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/AutoX/go-server/internal/config"
	"github.com/AutoX/go-server/internal/proc"
)

// ======================== Git 服务（调用系统 git 命令） ========================

func gitDir(dir string) string {
	if dir == "" {
		return config.AppDir
	}
	return dir
}

func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	proc.HideWindow(cmd)

	cmd.Dir = gitDir(dir)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// IsGitInstalled 检查 git 是否已安装
func IsGitInstalled() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// GetGitVersion 获取 git 版本
func GetGitVersion() string {
	cmd := exec.Command("git", "--version")
	proc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// GitRemote 远程仓库
type GitRemote struct {
	Name string `json:"name"`
	Refs struct {
		Fetch string `json:"fetch"`
		Push  string `json:"push"`
	} `json:"refs"`
}

// GitUser 用户配置
type GitUser struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// GitInfo git 综合信息
type GitInfo struct {
	Installed bool        `json:"installed"`
	Version   string      `json:"version"`
	Branch    string      `json:"branch"`
	Remotes   []GitRemote `json:"remotes"`
	User      GitUser     `json:"user"`
}

// GetGitInfo 获取 git 综合信息
func GetGitInfo(dir string) GitInfo {
	info := GitInfo{Remotes: []GitRemote{}}
	if !IsGitInstalled() {
		return info
	}
	info.Installed = true
	info.Version = GetGitVersion()

	if out, err := runGit(dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		info.Branch = strings.TrimSpace(out)
	}

	// 远程仓库
	if out, err := runGit(dir, "remote", "-v"); err == nil {
		seen := map[string]bool{}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			name := fields[0]
			if seen[name] {
				continue
			}
			seen[name] = true
			r := GitRemote{Name: name}
			r.Refs.Fetch = fields[1]
			r.Refs.Push = fields[1]
			info.Remotes = append(info.Remotes, r)
		}
	}

	// 用户配置
	if out, err := runGit(dir, "config", "user.name"); err == nil {
		info.User.Name = strings.TrimSpace(out)
	}
	if out, err := runGit(dir, "config", "user.email"); err == nil {
		info.User.Email = strings.TrimSpace(out)
	}
	return info
}

// GitCommit 提交记录
type GitCommit struct {
	Hash      string `json:"hash"`
	ShortHash string `json:"shortHash"`
	Message   string `json:"message"`
	Author    string `json:"author"`
	Date      string `json:"date"`
}

// GetRecentCommits 获取最近提交
func GetRecentCommits(maxCount int, dir string) ([]GitCommit, error) {
	if maxCount <= 0 {
		maxCount = 20
	}
	format := "%H%x1f%an%x1f%ad%x1f%s"
	out, err := runGit(dir, "log", fmt.Sprintf("-n%d", maxCount), "--date=iso", "--pretty=format:"+format)
	if err != nil {
		return []GitCommit{}, err
	}
	commits := []GitCommit{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\x1f")
		if len(parts) < 4 {
			continue
		}
		hash := parts[0]
		short := hash
		if len(hash) > 7 {
			short = hash[:7]
		}
		commits = append(commits, GitCommit{
			Hash: hash, ShortHash: short, Author: parts[1], Date: parts[2], Message: parts[3],
		})
	}
	return commits, nil
}

// GetCommitDiff 获取提交 diff
func GetCommitDiff(hash, dir string) (string, error) {
	out, err := runGit(dir, "diff", hash+"~1", hash)
	if err != nil {
		return out, err
	}
	return out, nil
}

// WorkingTreeStatus 工作区状态
type WorkingTreeStatus struct {
	Changed   []string `json:"changed"`
	Untracked []string `json:"untracked"`
}

// GetWorkingTreeStatus 获取工作区状态
func GetWorkingTreeStatus(dir string) (WorkingTreeStatus, error) {
	status := WorkingTreeStatus{Changed: []string{}, Untracked: []string{}}
	out, err := runGit(dir, "status", "--porcelain")
	if err != nil {
		return status, err
	}
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 4 {
			continue
		}
		code := line[:2]
		path := strings.TrimSpace(line[3:])
		if strings.HasPrefix(code, "??") {
			status.Untracked = append(status.Untracked, path)
		} else {
			status.Changed = append(status.Changed, path)
		}
	}
	return status, nil
}

// GetCurrentBranch 获取当前分支
func GetCurrentBranch(dir string) string {
	out, err := runGit(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// CommitFiles 提交文件
func CommitFiles(message string, files []string, dir string) (map[string]any, error) {
	if len(files) > 0 {
		args := append([]string{"add"}, files...)
		if _, err := runGit(dir, args...); err != nil {
			return nil, err
		}
	} else {
		if _, err := runGit(dir, "add", "."); err != nil {
			return nil, err
		}
	}
	if _, err := runGit(dir, "commit", "-m", message); err != nil {
		return nil, err
	}
	hash := ""
	if out, err := runGit(dir, "rev-parse", "HEAD"); err == nil {
		hash = strings.TrimSpace(out)
	}
	return map[string]any{"success": true, "hash": hash}, nil
}

// SetGitConfig 设置 git 配置
func SetGitConfig(key, value, dir string) error {
	_, err := runGit(dir, "config", key, value)
	return err
}

// SetRemote 设置远程仓库（存在则更新，否则新增）
func SetRemote(name, url, dir string) error {
	out, _ := runGit(dir, "remote")
	exists := false
	for _, r := range strings.Fields(out) {
		if r == name {
			exists = true
			break
		}
	}
	if exists {
		_, err := runGit(dir, "remote", "set-url", name, url)
		return err
	}
	_, err := runGit(dir, "remote", "add", name, url)
	return err
}

// RemoveRemote 删除远程仓库
func RemoveRemote(name, dir string) error {
	_, err := runGit(dir, "remote", "remove", name)
	return err
}

// PullRemote 拉取
func PullRemote(remote, branch, dir string) (map[string]any, error) {
	args := []string{"pull", remote}
	if branch != "" {
		args = append(args, branch)
	}
	out, err := runGit(dir, args...)
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, out)
	}
	return map[string]any{"summary": map[string]any{"output": out}}, nil
}

// PushRemote 推送
func PushRemote(remote, branch, dir string) (map[string]any, error) {
	if branch == "" {
		branch = GetCurrentBranch(dir)
	}
	out, err := runGit(dir, "push", remote, branch)
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, out)
	}
	return map[string]any{"pushed": []any{}, "remote": remote, "branch": branch, "output": out}, nil
}

// InstallGit 尝试自动安装 git
func InstallGit() (bool, string) {
	if IsGitInstalled() {
		return true, "Git 已安装: " + GetGitVersion()
	}
	return false, "未检测到 Git，请手动安装: https://git-scm.com/downloads"
}
