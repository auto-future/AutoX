package service

import (
	"encoding/base64"
	"testing"

	"github.com/AutoX/go-server/internal/dao"
)

// 1x1 JPEG
const tinyJPEGBase64 = "/9j/4AAQSkZJRgABAQEAYABgAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/wAALCAABAAEBAREA/8QAFAABAAAAAAAAAAAAAAAAAAAACf/EABQQAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQEAAD8AVN//2Q=="

// TestImageMIMEDetect verifies that non-standard extensions with correct MIME
// are recognized as images (not misclassified as generic files).
func TestImageMIMEDetect(t *testing.T) {
	rawJPEG, err := base64.StdEncoding.DecodeString(tinyJPEGBase64)
	if err != nil {
		t.Fatalf("decode jpeg: %v", err)
	}
	rawPNG, err := base64.StdEncoding.DecodeString(tinyPNGBase64)
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}

	cases := []struct {
		name     string
		att      dao.QueueAttachment
		wantType string
		wantMime string
	}{{
			name:     "jfif-ext-with-jpeg-mime",
			att:      dao.QueueAttachment{Name: "photo.jfif", Type: "image", Size: int64(len(rawJPEG)), MimeType: "image/jpeg", Content: tinyJPEGBase64},
			wantType: "image",
			wantMime: "image/jpeg",
		}, {
			name:     "no-ext-with-png-mime",
			att:      dao.QueueAttachment{Name: "photo", Type: "image", Size: int64(len(rawPNG)), MimeType: "image/png", Content: tinyPNGBase64},
			wantType: "image",
			wantMime: "image/png",
		}, {
			name:     "txt-ext-with-png-bytes-magic-sniff",
			att:      dao.QueueAttachment{Name: "photo.txt", Type: "file", Size: int64(len(rawPNG)), Content: tinyPNGBase64},
			wantType: "image",
			wantMime: "image/png",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := normalizeImageAttachment(tc.att)
			if result.Type != tc.wantType {
				t.Fatalf("Type = %q, want %q", result.Type, tc.wantType)
			}
			if result.MimeType != tc.wantMime {
				t.Fatalf("MimeType = %q, want %q", result.MimeType, tc.wantMime)
			}
			t.Logf("[%s] OK: Type=%s Mime=%s", tc.name, result.Type, result.MimeType)
		})
	}
}
