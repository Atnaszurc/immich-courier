package main

import "testing"

func TestParseVersion(t *testing.T) {
	for _, tc := range []struct {
		in   string
		nums [4]uint16
		text string
		pre  bool
	}{
		{"v0.2.0", [4]uint16{0, 2, 0, 0}, "0.2.0", false},
		{"v1.12.3-beta.1", [4]uint16{1, 12, 3, 0}, "1.12.3-beta.1", true},
		{"dev", [4]uint16{}, "dev", true},
		{"v1.99999.0", [4]uint16{}, "v1.99999.0", true},
	} {
		nums, text, pre := parseVersion(tc.in)
		if nums != tc.nums || text != tc.text || pre != tc.pre {
			t.Errorf("parseVersion(%q) = %v %q %v, want %v %q %v", tc.in, nums, text, pre, tc.nums, tc.text, tc.pre)
		}
	}
}

func TestVersionInfoLengths(t *testing.T) {
	b := versionInfo("v0.2.0")
	if got := int(b[0]) | int(b[1])<<8; got != len(b) {
		t.Fatalf("wLength %d, buffer %d", got, len(b))
	}
	if len(b)%4 != 0 {
		// The last child (Translation's DWORD value) ends aligned.
		t.Fatalf("length %d not a multiple of 4", len(b))
	}
}
