package tools

import "testing"

func TestKeyNameToVK(t *testing.T) {
	cases := []struct {
		name string
		want uint16
		ok   bool
	}{
		{"ctrl", 0x11, true},
		{"control", 0x11, true},
		{"alt", 0x12, true},
		{"shift", 0x10, true},
		{"win", 0x5B, true},
		{"enter", 0x0D, true},
		{"tab", 0x09, true},
		{"space", 0x20, true},
		{"f5", 0x74, true},
		{"f12", 0x7B, true},
		{"a", 0x41, true},
		{"A", 0x41, true},
		{"z", 0x5A, true},
		{"5", 0x35, true},
		{"xyz", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := keyNameToVK(c.name)
		if got != c.want || ok != c.ok {
			t.Errorf("keyNameToVK(%q) = (%#x, %v), want (%#x, %v)", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestParseKeyCombo(t *testing.T) {
	down, up, err := parseKeyCombo("ctrl+c")
	if err != nil {
		t.Fatalf("parseKeyCombo(ctrl+c) 返回错误: %v", err)
	}
	if len(down) != 2 || down[0] != 0x11 || down[1] != 0x43 {
		t.Errorf("按下序列错误: %#v，期望 [0x11, 0x43]", down)
	}
	// 抬起顺序应为逆序 [0x43, 0x11]
	if len(up) != 2 || up[0] != 0x43 || up[1] != 0x11 {
		t.Errorf("抬起序列错误: %#v，期望 [0x43, 0x11]", up)
	}
}

func TestParseKeyComboInvalid(t *testing.T) {
	if _, _, err := parseKeyCombo("木马键"); err == nil {
		t.Errorf("期望非法键名返回错误")
	}
	if _, _, err := parseKeyCombo(""); err == nil {
		t.Errorf("期望空输入返回错误")
	}
}

func TestAbsInt(t *testing.T) {
	if absInt(5) != 5 || absInt(-5) != 5 || absInt(0) != 0 {
		t.Errorf("absInt 行为错误")
	}
}
