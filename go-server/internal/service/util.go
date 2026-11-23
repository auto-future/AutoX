package service

import "encoding/base64"

// base64Encode Base64 编码
func base64Encode(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}
