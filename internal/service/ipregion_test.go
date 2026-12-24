package service

import (
	"net/netip"
	"strings"
	"testing"
)

func TestFormatRegionForIP(t *testing.T) {
	cases := []struct {
		ip, raw, want string
	}{
		{"127.0.0.1", "Reserved|Reserved|Reserved|0|0", "本地网络"},
		{"192.168.1.2", "Reserved|Reserved|Reserved|0|0", "本地网络"},
		{"::1", "", "本地网络"},
		{"198.51.100.9", "Reserved|Reserved|Reserved|0|0", "保留地址"},
		{"114.114.114.114", "中国|江苏省|南京市|南京新锋信息|CN", "中国 江苏省 南京市 南京新锋信息"},
		{"123.123.123.123", "中国|北京市|北京市|联通|CN", "中国 北京市 联通"},
		{"8.8.8.8", "United States|California|Mountain View|Google LLC|US", "United States California Mountain View Google LLC"},
		{"8.8.8.8", "", ""},
	}
	for _, c := range cases {
		if got := formatRegionForIP(c.ip, c.raw); got != c.want {
			t.Errorf("formatRegionForIP(%s, %q) = %q, want %q", c.ip, c.raw, got, c.want)
		}
	}
	if !isLocalIP(netip.MustParseAddr("10.0.0.1")) || !isLocalIP(netip.MustParseAddr("fe80::1")) {
		t.Fatal("private/link-local addresses should be local")
	}
}

func TestNormalizeStoredRegion(t *testing.T) {
	cases := map[string]string{
		"Reserved Reserved Reserved":          "保留地址",
		"Reserved|Reserved|Reserved|0|0":      "保留地址",
		"中国|江苏省|南京市|电信|CN":                    "中国 江苏省 南京市 电信",
		"中国 北京市 北京市 联通":                       "中国 北京市 联通",
		"Reserved Reserved Reserved Reserved": "保留地址",
	}
	for raw, want := range cases {
		if got := normalizeStoredRegion(raw); got != want {
			t.Errorf("normalizeStoredRegion(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestEmbeddedIPRegionLookup(t *testing.T) {
	v4, v6 := embeddedRegionDBs()
	if !v4.ready() || !v6.ready() {
		t.Skip("ip2region xdb databases are fetched at build time; skipping embedded lookup")
	}
	app := newTaskTestApp(t)
	if got := app.LookupRegion("114.114.114.114"); !strings.Contains(got, "中国") {
		t.Fatalf("ipv4 lookup = %q", got)
	}
	if got := app.LookupRegion("2400:3200::1"); !strings.Contains(got, "中国") {
		t.Fatalf("ipv6 lookup = %q", got)
	}
	if got := app.LookupRegion("127.0.0.1"); got != "本地网络" {
		t.Fatalf("loopback lookup = %q", got)
	}
	status := app.IP.Status()
	if ready, _ := status["ready"].(bool); !ready {
		t.Fatalf("status ready = %v", status)
	}
	v4Status := status["ipv4"].(regionStatus)
	v6Status := status["ipv6"].(regionStatus)
	if !v4Status.Ready || !v6Status.Ready || v4Status.Size <= 0 || v6Status.Size <= 0 {
		t.Fatalf("status databases = %+v %+v", v4Status, v6Status)
	}
}
