package service

import "testing"

func TestStripRoundMarkers(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"纯轮次注释", "<!-- round:49 -->", ""},
		{"注释后带空格换行", "  <!-- round:49 -->\n\n", ""},
		{"注释后带实际内容", "<!-- round:49 -->\n我先读取配置文件", "我先读取配置文件"},
		{"实际内容在前", "实际思考内容", "实际思考内容"},
		{"大小写与空格变体", "<!-- ROUND: 66 -->", ""},
		{"多层注释", "<!-- round:1 -->\n<!-- round:2 -->\n真正思考", "真正思考"},
		{"空字符串", "", ""},
		{"纯空白", "   \n\t ", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := stripRoundMarkers(c.in); got != c.want {
				t.Fatalf("stripRoundMarkers(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
