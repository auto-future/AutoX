package tools

import (
	"bufio"
	"io"
	"os"
)

// ReadFileByLine 按行读取文件内容
// filePath: 文件路径
// handler: 处理每一行的回调函数，返回 false 可提前终止读取
func ReadFileByLine(filePath string, handler func(line string) bool) error {
	// 1. 打开文件
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	// 2. 创建带缓冲的 Reader
	// 默认 bufio 缓冲区为 4KB，对于大文件日志读取，建议调整为 64KB 以减少系统调用次数
	reader := bufio.NewReaderSize(file, 64*1024)

	// 3. 创建 Scanner 并配置缓冲区
	scanner := bufio.NewScanner(reader)

	// 关键优化：设置初始缓冲区和最大令牌长度
	// 默认最大行长度为 64KB，如果日志中包含 Base64 等超长字段，需调大第二个参数
	// 这里设置为初始 64KB，最大允许 10MB 的单行长度，防止 "token too long" panic
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)

	// 4. 逐行读取
	for scanner.Scan() {
		// scanner.Text() 会自动去除末尾的换行符，并返回字符串拷贝（安全，不会引用底层缓冲）
		line := scanner.Text()

		// 调用外部传入的处理函数
		// 如果 handler 返回 false，则停止读取
		if !handler(line) {
			break
		}
	}

	// 5. 检查扫描过程中是否发生错误（如 IO 错误或超出最大行限制）
	if err := scanner.Err(); err != nil {
		// 如果是预期的 EOF 或其他非致命错误，可根据业务需求忽略或记录
		if err != io.EOF {
			return err
		}
	}

	return nil
}
