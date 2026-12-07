package api

import (
	"net/http"

	"github.com/AutoX/go-server/internal/service"
)

// ======================== 版本信息 ========================

func handleVersion(w http.ResponseWriter, r *http.Request) {
	branch := ""
	lastCommit := ""
	lastCommitDate := ""
	pendingChanges := 0

	if service.IsGitInstalled() {
		branch = service.GetCurrentBranch("")
		if commits, err := service.GetRecentCommits(1, ""); err == nil && len(commits) > 0 {
			lastCommit = commits[0].ShortHash
			lastCommitDate = commits[0].Date
		}
		if status, err := service.GetWorkingTreeStatus(""); err == nil {
			pendingChanges = len(status.Changed) + len(status.Untracked)
		}
	}

	writeOK(w, map[string]any{
		"version":        "V1.0.0",
		"branch":         branch,
		"lastCommit":     lastCommit,
		"lastCommitDate": lastCommitDate,
		"pendingChanges": pendingChanges,
	})
}

// ======================== 文件 ========================

func handleFileTree(w http.ResponseWriter, r *http.Request) {
	tree := service.BuildFileTree(queryStr(r, "path"))
	writeOK(w, tree)
}

func handleFileContentGet(w http.ResponseWriter, r *http.Request) {
	path := queryStr(r, "path")
	if path == "" {
		writeError(w, http.StatusBadRequest, "Missing path parameter")
		return
	}
	content, err := service.ReadFileContent(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"content": content})
}

func handleFileContentPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Path == "" {
		writeError(w, http.StatusBadRequest, "Missing path or content")
		return
	}
	if err := service.WriteFileContent(body.Path, body.Content); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"success": true})
}

func handleFileDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := service.DeletePath(body.Path); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"success": true})
}

func handleFileCopy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Src     string `json:"src"`
		DestDir string `json:"destDir"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target, err := service.CopyPath(body.Src, body.DestDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"target": target})
}

func handleFileMove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Src     string `json:"src"`
		DestDir string `json:"destDir"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target, err := service.MovePath(body.Src, body.DestDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"target": target})
}

func handleFileRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path    string `json:"path"`
		NewName string `json:"newName"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target, err := service.RenamePath(body.Path, body.NewName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"target": target})
}

func handleFileMkdir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ParentDir string `json:"parentDir"`
		Name      string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target, err := service.MkdirPath(body.ParentDir, body.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"target": target})
}

// ======================== Git ========================

func gitDirFrom(r *http.Request) string {
	if d := queryStr(r, "projectDir"); d != "" {
		return d
	}
	return ""
}

func handleGitInfo(w http.ResponseWriter, r *http.Request) {
	writeOK(w, service.GetGitInfo(gitDirFrom(r)))
}

func handleGitHistory(w http.ResponseWriter, r *http.Request) {
	maxCount := queryInt(r, "maxCount", 20)
	commits, err := service.GetRecentCommits(maxCount, gitDirFrom(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, commits)
}

func handleGitDiff(w http.ResponseWriter, r *http.Request) {
	hash := queryStr(r, "hash")
	if hash == "" {
		writeError(w, http.StatusBadRequest, "Missing hash parameter")
		return
	}
	diff, err := service.GetCommitDiff(hash, gitDirFrom(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"diff": diff})
}

func handleGitStatus(w http.ResponseWriter, r *http.Request) {
	status, err := service.GetWorkingTreeStatus(gitDirFrom(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, status)
}

func handleGitCommit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Message    string   `json:"message"`
		Files      []string `json:"files"`
		ProjectDir string   `json:"projectDir"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Message == "" {
		writeError(w, http.StatusBadRequest, "Missing commit message")
		return
	}
	dir := body.ProjectDir
	if dir == "" {
		dir = gitDirFrom(r)
	}
	result, err := service.CommitFiles(body.Message, body.Files, dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, result)
}

func handleGitConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key        string `json:"key"`
		Value      string `json:"value"`
		ProjectDir string `json:"projectDir"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Key == "" {
		writeError(w, http.StatusBadRequest, "缺少 key 或 value")
		return
	}
	dir := body.ProjectDir
	if dir == "" {
		dir = gitDirFrom(r)
	}
	if err := service.SetGitConfig(body.Key, body.Value, dir); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"success": true})
}

func handleGitRemote(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name       string `json:"name"`
		URL        string `json:"url"`
		ProjectDir string `json:"projectDir"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Name == "" || body.URL == "" {
		writeError(w, http.StatusBadRequest, "缺少 name 或 url")
		return
	}
	dir := body.ProjectDir
	if dir == "" {
		dir = gitDirFrom(r)
	}
	if err := service.SetRemote(body.Name, body.URL, dir); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"success": true})
}

func handleGitRemoteDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "缺少远程仓库名称")
		return
	}
	if err := service.RemoveRemote(name, gitDirFrom(r)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{"success": true})
}

func handleGitPull(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Remote     string `json:"remote"`
		Branch     string `json:"branch"`
		ProjectDir string `json:"projectDir"`
	}
	_ = readJSON(r, &body)
	remote := body.Remote
	if remote == "" {
		remote = "origin"
	}
	dir := body.ProjectDir
	if dir == "" {
		dir = gitDirFrom(r)
	}
	result, err := service.PullRemote(remote, body.Branch, dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, result)
}

func handleGitPush(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Remote     string `json:"remote"`
		Branch     string `json:"branch"`
		ProjectDir string `json:"projectDir"`
	}
	_ = readJSON(r, &body)
	remote := body.Remote
	if remote == "" {
		remote = "origin"
	}
	dir := body.ProjectDir
	if dir == "" {
		dir = gitDirFrom(r)
	}
	result, err := service.PushRemote(remote, body.Branch, dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, result)
}

func handleGitInstall(w http.ResponseWriter, r *http.Request) {
	ok, msg := service.InstallGit()
	writeOK(w, map[string]any{"success": ok, "message": msg})
}
