//go:build !windows

package main

import "log"

// messageBox 非 Windows 平台无原生弹窗，退化为日志输出
func messageBox(title, text string) {
	log.Printf("[MessageBox] %s: %s", title, text)
}
