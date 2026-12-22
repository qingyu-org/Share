package service

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/logger"
)

const (
	xdbHeaderInfoLength = 256
	xdbVectorIndexCols  = 256
	xdbVectorIndexRows  = 256
	xdbVectorIndexSize  = 8
	xdbSegmentIndexSize = 14
	xdbMinSize          = xdbHeaderInfoLength + xdbVectorIndexCols*xdbVectorIndexRows*xdbVectorIndexSize
)

var defaultXDBMirrors = []string{
	"https://cdn.jsdelivr.net/gh/lionsoul2014/ip2region@master/data/ip2region_v4.xdb",
	"https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v4.xdb",
}

type IPRegion struct {
	mu       sync.RWMutex
	cfg      *config.Settings
	dataRoot string
	http     *http.Client
	content  []byte
	mtime    time.Time
	loaded   bool
	dlMu     sync.Mutex
}

func NewIPRegion(cfg *config.Settings, dataRoot string, client *http.Client) *IPRegion {
	return &IPRegion{cfg: cfg, dataRoot: dataRoot, http: client}
}

func (r *IPRegion) Path() string {
	configured := strings.TrimSpace(r.cfg.String("ip2region_xdb_path"))
	if configured != "" {
		if filepath.IsAbs(configured) {
			return configured
		}
		return filepath.Join(r.dataRoot, configured)
	}
	return filepath.Join(r.dataRoot, "ip2region.xdb")
}

func (r *IPRegion) load() []byte {
	path := r.Path()
	st, err := os.Stat(path)
	if err != nil {
		r.mu.Lock()
		r.content = nil
		r.loaded = false
		r.mu.Unlock()
		return nil
	}
	r.mu.RLock()
	if r.loaded && r.mtime.Equal(st.ModTime()) {
		content := r.content
		r.mu.RUnlock()
		return content
	}
	r.mu.RUnlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loaded && r.mtime.Equal(st.ModTime()) {
		return r.content
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) < xdbMinSize {
		if err != nil {
			logger.Warnf("读取 ip2region 数据库失败: %v", err)
		} else {
			logger.Warnf("ip2region 数据库文件过小，已忽略: %s", path)
		}
		r.content = nil
		r.loaded = false
		return nil
	}
	r.content = data
	r.mtime = st.ModTime()
	r.loaded = true
	return data
}

func (r *IPRegion) search(ipStr string) string {
	parsed := net.ParseIP(strings.TrimSpace(ipStr))
	if parsed == nil {
		return ""
	}
	v4 := parsed.To4()
	if v4 == nil {
		return ""
	}
	ipInt := uint32(v4[0])<<24 | uint32(v4[1])<<16 | uint32(v4[2])<<8 | uint32(v4[3])
	content := r.load()
	if content == nil {
		return ""
	}
	il0 := (ipInt >> 24) & 0xFF
	il1 := (ipInt >> 16) & 0xFF
	vectorOffset := xdbHeaderInfoLength + int(il0*xdbVectorIndexCols+il1)*xdbVectorIndexSize
	if vectorOffset+8 > len(content) {
		return ""
	}
	startPtr := binary.LittleEndian.Uint32(content[vectorOffset : vectorOffset+4])
	endPtr := binary.LittleEndian.Uint32(content[vectorOffset+4 : vectorOffset+8])
	if startPtr == 0 || endPtr < startPtr {
		return ""
	}
	low, high := 0, int((endPtr-startPtr)/xdbSegmentIndexSize)
	for low <= high {
		mid := (low + high) >> 1
		pos := int(startPtr) + mid*xdbSegmentIndexSize
		if pos+14 > len(content) {
			return ""
		}
		segStart := binary.LittleEndian.Uint32(content[pos : pos+4])
		segEnd := binary.LittleEndian.Uint32(content[pos+4 : pos+8])
		if ipInt < segStart {
			high = mid - 1
		} else if ipInt > segEnd {
			low = mid + 1
		} else {
			dataLen := int(binary.LittleEndian.Uint16(content[pos+8 : pos+10]))
			dataPtr := int(binary.LittleEndian.Uint32(content[pos+10 : pos+14]))
			if dataPtr+dataLen > len(content) || dataLen < 0 {
				return ""
			}
			return string(content[dataPtr : dataPtr+dataLen])
		}
	}
	return ""
}

func normalizeRegion(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" || raw == "|||" {
		return ""
	}
	parts := strings.Split(raw, "|")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && p != "0" {
			cleaned = append(cleaned, p)
		}
	}
	if len(cleaned) > 5 {
		cleaned = cleaned[:5]
	}
	return strings.Join(cleaned, " ")
}

func (r *IPRegion) Lookup(ip string) string {
	if !r.cfg.Bool("ip2region_enabled") {
		return ""
	}
	return normalizeRegion(r.search(ip))
}

func (r *IPRegion) Status() map[string]any {
	path := r.Path()
	st, err := os.Stat(path)
	size := int64(0)
	exists := false
	if err == nil {
		size = st.Size()
		exists = size >= xdbMinSize
	}
	return map[string]any{
		"enabled":       r.cfg.Bool("ip2region_enabled"),
		"auto_download": r.cfg.Bool("ip2region_auto_download"),
		"path":          path,
		"exists":        exists,
		"size":          size,
		"download_url":  r.cfg.String("ip2region_download_url"),
	}
}

func (r *IPRegion) Download(ctx context.Context, customURL string) map[string]any {
	configured := strings.TrimSpace(r.cfg.String("ip2region_download_url"))
	candidates := []string{}
	if customURL != "" {
		candidates = append(candidates, customURL)
	} else {
		if configured != "" {
			candidates = append(candidates, configured)
		}
		candidates = append(candidates, defaultXDBMirrors...)
	}
	seen := map[string]bool{}
	var unique []string
	for _, c := range candidates {
		if c != "" && !seen[c] {
			seen[c] = true
			unique = append(unique, c)
		}
	}
	path := r.Path()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	r.dlMu.Lock()
	defer r.dlMu.Unlock()
	var errs []string
	for _, candidate := range unique {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate, nil)
		if err != nil {
			errs = append(errs, candidate+" -> "+err.Error())
			continue
		}
		req.Header.Set("User-Agent", "QingyuShare/ip2region")
		client := r.http
		if client == nil {
			client = &http.Client{Timeout: 60 * time.Second}
		}
		resp, err := client.Do(req)
		if err != nil {
			errs = append(errs, candidate+" -> "+err.Error())
			continue
		}
		if resp.StatusCode != 200 {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			errs = append(errs, fmt.Sprintf("%s -> HTTP %d", candidate, resp.StatusCode))
			continue
		}
		tmp, err := os.CreateTemp(filepath.Dir(path), "ip2region-*.xdb.tmp")
		if err != nil {
			_ = resp.Body.Close()
			errs = append(errs, candidate+" -> "+err.Error())
			continue
		}
		tmpName := tmp.Name()
		total, copyErr := io.Copy(tmp, resp.Body)
		_ = resp.Body.Close()
		_ = tmp.Close()
		if copyErr != nil {
			_ = os.Remove(tmpName)
			errs = append(errs, candidate+" -> "+copyErr.Error())
			continue
		}
		if total < xdbMinSize {
			_ = os.Remove(tmpName)
			errs = append(errs, fmt.Sprintf("%s -> 文件过小 (%d 字节)", candidate, total))
			continue
		}
		if err := os.Rename(tmpName, path); err != nil {
			_ = os.Remove(tmpName)
			errs = append(errs, candidate+" -> "+err.Error())
			continue
		}
		r.mu.Lock()
		r.loaded = false
		r.content = nil
		r.mu.Unlock()
		logger.Infof("ip2region 数据库已更新: %s (%d 字节)", path, total)
		return map[string]any{"ok": true, "path": path, "size": total}
	}
	return map[string]any{"ok": false, "path": path, "errors": errs}
}

func (r *IPRegion) EnsureXDB(ctx context.Context) {
	if !r.cfg.Bool("ip2region_enabled") {
		return
	}
	path := r.Path()
	if st, err := os.Stat(path); err == nil && st.Size() >= xdbMinSize {
		return
	}
	if !r.cfg.Bool("ip2region_auto_download") {
		logger.Infof("ip2region 数据库不存在，且未开启自动下载，IP 归属地将显示为空")
		return
	}
	logger.Infof("ip2region 数据库不存在，开始自动下载...")
	result := r.Download(ctx, "")
	if ok, _ := result["ok"].(bool); !ok {
		payload, _ := json.Marshal(result["errors"])
		logger.Warnf("ip2region 数据库自动下载失败: %s", string(payload))
	}
}
