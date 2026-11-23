package main

import (
	"io/fs"
	"testing/fstest"
)

// newLoadingFS 构造只含启动占位页的内存文件系统，供 Wails AssetServer 使用。
// 窗口创建后会在 OnStartup 中立即跳转到本地 HTTP 服务，因此这里只需一个占位页。
func newLoadingFS() fs.FS {
	return fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: loadingHTML,
		},
	}
}
