package service

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/ipdata"
	"github.com/qingyu-org/Share/internal/logger"
)

const (
	ip2regionV4File = "ip2region_v4.xdb"
	ip2regionV6File = "ip2region_v6.xdb"
)

var countryCodeRe = regexp.MustCompile(`^[A-Z]{2}$`)

type regionDB struct {
	mu       sync.Mutex
	searcher *xdb.Searcher
	size     int
	source   string
	err      error
}

func newRegionDB(version *xdb.Version, data []byte, source string) *regionDB {
	if len(data) <= xdb.XdbBufferMinBytes {
		return &regionDB{source: source, err: fmt.Errorf("文件过小")}
	}
	header, err := xdb.LoadHeaderFromBuff(data)
	if err != nil {
		return &regionDB{source: source, err: err}
	}
	ver, err := xdb.VersionFromHeader(header)
	if err != nil {
		return &regionDB{source: source, err: err}
	}
	if ver.Id != version.Id {
		return &regionDB{source: source, err: fmt.Errorf("IP 版本不匹配")}
	}
	searcher, err := xdb.NewWithBuffer(ver, data)
	if err != nil {
		return &regionDB{source: source, err: err}
	}
	return &regionDB{searcher: searcher, size: len(data), source: source}
}

func (db *regionDB) ready() bool {
	return db != nil && db.searcher != nil
}

func (db *regionDB) search(ip string) string {
	if !db.ready() {
		return ""
	}
	// The upstream Searcher keeps an io counter on the instance, so guard the
	// shared buffer-backed searcher. Lookups are sub-microsecond in practice.
	db.mu.Lock()
	defer db.mu.Unlock()
	region, err := db.searcher.Search(ip)
	if err != nil {
		return ""
	}
	return region
}

var embeddedRegions struct {
	once sync.Once
	v4   *regionDB
	v6   *regionDB
}

func embeddedRegionDBs() (v4, v6 *regionDB) {
	embeddedRegions.once.Do(func() {
		if data, ok := ipdata.Read(ip2regionV4File); ok {
			embeddedRegions.v4 = newRegionDB(xdb.IPv4, data, "内置 IPv4")
		} else {
			embeddedRegions.v4 = &regionDB{source: "内置 IPv4", err: fmt.Errorf("未随构建打包")}
		}
		if data, ok := ipdata.Read(ip2regionV6File); ok {
			embeddedRegions.v6 = newRegionDB(xdb.IPv6, data, "内置 IPv6")
		} else {
			embeddedRegions.v6 = &regionDB{source: "内置 IPv6", err: fmt.Errorf("未随构建打包")}
		}
	})
	return embeddedRegions.v4, embeddedRegions.v6
}

type IPRegion struct {
	cfg      *config.Settings
	dataRoot string

	fileMu    sync.Mutex
	fileCache map[string]cachedFileDB
}

type cachedFileDB struct {
	modTime time.Time
	db      *regionDB
}

func NewIPRegion(cfg *config.Settings, dataRoot string, _ *http.Client) *IPRegion {
	return &IPRegion{cfg: cfg, dataRoot: dataRoot, fileCache: map[string]cachedFileDB{}}
}

func (r *IPRegion) customPath() string {
	configured := strings.TrimSpace(r.cfg.String("ip2region_xdb_path"))
	if configured == "" {
		return ""
	}
	if filepath.IsAbs(configured) {
		return configured
	}
	return filepath.Join(r.dataRoot, configured)
}

// Path returns the legacy configurable IPv4 database path.
func (r *IPRegion) Path() string {
	if p := r.customPath(); p != "" {
		return p
	}
	return filepath.Join(r.dataRoot, "ip2region_v4.xdb")
}

func (r *IPRegion) loadFileDB(path string, version *xdb.Version) *regionDB {
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Warnf("读取 ip2region 数据库失败: %v", err)
		}
		return nil
	}
	r.fileMu.Lock()
	if cached, ok := r.fileCache[path]; ok && cached.modTime.Equal(st.ModTime()) {
		r.fileMu.Unlock()
		return cached.db
	}
	r.fileMu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		logger.Warnf("读取 ip2region 数据库失败: %v", err)
		return nil
	}
	db := newRegionDB(version, data, path)
	if db.err != nil {
		logger.Warnf("ip2region 数据库无效 %s: %v", path, db.err)
		return nil
	}
	r.fileMu.Lock()
	if r.fileCache == nil {
		r.fileCache = map[string]cachedFileDB{}
	}
	r.fileCache[path] = cachedFileDB{modTime: st.ModTime(), db: db}
	r.fileMu.Unlock()
	return db
}

func (r *IPRegion) databases() (v4, v6 *regionDB) {
	ev4, ev6 := embeddedRegionDBs()
	v4, v6 = ev4, ev6
	if custom := r.customPath(); custom != "" {
		if db := r.loadFileDB(custom, xdb.IPv4); db != nil {
			v4 = db
		}
	}
	// Optional runtime drops under data/ allow a self-hosted override without
	// rebuilding; the embedded copies remain the default.
	if dataRoot := strings.TrimSpace(r.dataRoot); dataRoot != "" {
		if v4 == nil || !v4.ready() {
			if db := r.loadFileDB(filepath.Join(dataRoot, ip2regionV4File), xdb.IPv4); db != nil {
				v4 = db
			}
		}
		if v6 == nil || !v6.ready() {
			if db := r.loadFileDB(filepath.Join(dataRoot, ip2regionV6File), xdb.IPv6); db != nil {
				v6 = db
			}
		}
	}
	return v4, v6
}

func isLocalIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast()
}

func cleanRegionParts(raw string) (parts []string, hadReserved bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" || raw == "|||" {
		return nil, false
	}
	rawParts := strings.Split(raw, "|")
	cleaned := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		p = strings.TrimSpace(p)
		if p == "" || p == "0" {
			continue
		}
		lower := strings.ToLower(p)
		if lower == "reserved" || strings.HasPrefix(lower, "reserved") || lower == "unknown" || p == "-" {
			hadReserved = true
			continue
		}
		cleaned = append(cleaned, p)
	}
	if len(cleaned) >= 2 && countryCodeRe.MatchString(cleaned[len(cleaned)-1]) {
		cleaned = cleaned[:len(cleaned)-1]
	}
	// Collapse duplicate adjacent admin divisions such as 北京市 / 北京市.
	out := make([]string, 0, len(cleaned))
	for _, p := range cleaned {
		if len(out) > 0 && out[len(out)-1] == p {
			continue
		}
		out = append(out, p)
	}
	return out, hadReserved
}

func formatRegionForIP(ip, raw string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err == nil {
		addr = addr.Unmap()
		if isLocalIP(addr) {
			return "本地网络"
		}
	}
	parts, hadReserved := cleanRegionParts(raw)
	if len(parts) == 0 {
		if hadReserved {
			if err == nil && addr.IsUnspecified() {
				return "保留地址"
			}
			return "保留地址"
		}
		return ""
	}
	return strings.Join(parts, " ")
}

// normalizeStoredRegion cleans region labels that were already persisted by
// older versions (for example the raw "Reserved Reserved Reserved" text).
func normalizeStoredRegion(raw string) string {
	fields := strings.Fields(strings.ReplaceAll(strings.TrimSpace(raw), "|", " "))
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, p := range fields {
		p = strings.TrimSpace(p)
		if p == "" || p == "0" {
			continue
		}
		lower := strings.ToLower(p)
		if lower == "reserved" || strings.HasPrefix(lower, "reserved") || lower == "unknown" || p == "-" {
			continue
		}
		if len(parts) > 0 && parts[len(parts)-1] == p {
			continue
		}
		parts = append(parts, p)
	}
	if len(parts) >= 2 && countryCodeRe.MatchString(parts[len(parts)-1]) {
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 {
		return "保留地址"
	}
	return strings.Join(parts, " ")
}

func (r *IPRegion) lookup(ip string) string {
	if !r.cfg.Bool("ip2region_enabled") {
		return ""
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ""
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return "本地网络"
	}
	v4, v6 := r.databases()
	var raw string
	if addr.Is4() {
		if v4 != nil {
			raw = v4.search(addr.String())
		}
	} else if v6 != nil {
		raw = v6.search(addr.String())
	}
	return formatRegionForIP(addr.String(), raw)
}

func (r *IPRegion) Lookup(ip string) string {
	return r.lookup(ip)
}

type regionStatus struct {
	Ready  bool   `json:"ready"`
	Size   int64  `json:"size"`
	Source string `json:"source"`
	Path   string `json:"path"`
}

func (r *IPRegion) Status() map[string]any {
	v4, v6 := r.databases()
	v4Status := regionStatus{Ready: v4 != nil && v4.ready(), Size: int64(dbSize(v4)), Source: "内置 IPv4"}
	v6Status := regionStatus{Ready: v6 != nil && v6.ready(), Size: int64(dbSize(v6)), Source: "内置 IPv6"}
	if custom := r.customPath(); custom != "" && v4 != nil && v4.source == custom {
		v4Status.Source = "自定义 IPv4"
		v4Status.Path = custom
	} else {
		v4Status.Path = "embedded://" + ip2regionV4File
	}
	if v6 != nil && filepath.IsAbs(v6.source) {
		v6Status.Source = "自定义 IPv6"
		v6Status.Path = v6.source
	} else {
		v6Status.Path = "embedded://" + ip2regionV6File
	}
	readyV4, readyV6 := v4Status.Ready, v6Status.Ready
	exists := readyV4 || readyV6
	return map[string]any{
		"enabled":    r.cfg.Bool("ip2region_enabled"),
		"exists":     exists,
		"ready":      readyV4 && readyV6,
		"builtin":    true,
		"path":       "内置 ip2region（IPv4 + IPv6）",
		"size":       v4Status.Size + v6Status.Size,
		"ipv4":       v4Status,
		"ipv6":       v6Status,
		"updated_at": "构建时下载",
	}
}

func dbSize(db *regionDB) int {
	if db == nil {
		return 0
	}
	return db.size
}

// Download is kept for API compatibility. The databases are embedded at build
// time, so this only re-checks the configured/embedded files.
func (r *IPRegion) Download(_ context.Context, _ string) map[string]any {
	status := r.Status()
	ready, _ := status["ready"].(bool)
	status["ok"] = ready
	if !ready {
		status["errors"] = []string{"内置 ip2region 数据库未随本次构建打包；请重新构建镜像以下载最新 XDB"}
	}
	return status
}

func (r *IPRegion) EnsureXDB(_ context.Context) {
	v4, v6 := r.databases()
	if v4 != nil && v4.ready() && v6 != nil && v6.ready() {
		logger.Infof("ip2region 内置数据库已就绪: IPv4 %d 字节, IPv6 %d 字节", dbSize(v4), dbSize(v6))
		return
	}
	logger.Warnf("ip2region 内置数据库不完整: IPv4=%v IPv6=%v（详情见系统与 IP 库页面）", v4 != nil && v4.ready(), v6 != nil && v6.ready())
}
