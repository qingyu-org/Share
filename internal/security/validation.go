package security

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var illegalFilenameChars = regexp.MustCompile(`[\\/*?:"<>|\x00-\x1F]`)
var multiUnderscore = regexp.MustCompile(`_+`)

// SanitizeFilename strips path components, replaces illegal characters, and
// bounds the name to 255 runes, matching core.utils.sanitize_filename.
func SanitizeFilename(filename string) string {
	filename = strings.ReplaceAll(filename, "\\", "/")
	if idx := strings.LastIndex(filename, "/"); idx >= 0 {
		filename = filename[idx+1:]
	}
	cleaned := illegalFilenameChars.ReplaceAllString(filename, "_")
	cleaned = strings.ReplaceAll(cleaned, " ", "_")
	cleaned = multiUnderscore.ReplaceAllString(cleaned, "_")
	cleaned = strings.Trim(cleaned, "._")
	if cleaned == "" {
		cleaned = "unnamed_file"
	}
	if utf8.RuneCountInString(cleaned) > 255 {
		runes := []rune(cleaned)
		cleaned = string(runes[:255])
	}
	return cleaned
}

// File validation -------------------------------------------------------------

type FileKind struct {
	Name       string
	Extensions []string
	MIMEs      []string
	Signatures [][]byte
}

var FileKinds = []FileKind{
	{"png", []string{".png"}, []string{"image/png"}, [][]byte{[]byte("\x89PNG\r\n\x1a\n")}},
	{"jpg", []string{".jpg", ".jpeg"}, []string{"image/jpeg"}, [][]byte{[]byte("\xff\xd8\xff")}},
	{"gif", []string{".gif"}, []string{"image/gif"}, [][]byte{[]byte("GIF87a"), []byte("GIF89a")}},
	{"webp", []string{".webp"}, []string{"image/webp"}, nil},
	{"bmp", []string{".bmp"}, []string{"image/bmp", "image/x-ms-bmp"}, [][]byte{[]byte("BM")}},
	{"pdf", []string{".pdf"}, []string{"application/pdf"}, [][]byte{[]byte("%PDF")}},
	{"zip", []string{".zip", ".docx", ".xlsx", ".pptx", ".apk", ".jar"}, []string{
		"application/zip", "application/x-zip-compressed",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"application/java-archive", "application/vnd.android.package-archive",
	}, [][]byte{[]byte("PK\x03\x04"), []byte("PK\x05\x06"), []byte("PK\x07\x08")}},
	{"rar", []string{".rar"}, []string{"application/x-rar-compressed", "application/vnd.rar"}, [][]byte{[]byte("Rar!\x1a\x07\x00"), []byte("Rar!\x1a\x07\x01\x00")}},
	{"7z", []string{".7z"}, []string{"application/x-7z-compressed"}, [][]byte{[]byte("7z\xbc\xaf'\x1c")}},
	{"gz", []string{".gz", ".tgz"}, []string{"application/gzip", "application/x-gzip"}, [][]byte{[]byte("\x1f\x8b")}},
	{"mp3", []string{".mp3"}, []string{"audio/mpeg"}, [][]byte{[]byte("ID3"), []byte("\xff\xfb"), []byte("\xff\xf3"), []byte("\xff\xf2")}},
	{"mp4", []string{".mp4", ".m4a", ".mov"}, []string{"video/mp4", "audio/mp4", "video/quicktime"}, nil},
	{"exe", []string{".exe", ".dll", ".sys"}, []string{"application/x-msdownload", "application/x-dosexec"}, [][]byte{[]byte("MZ")}},
	{"elf", []string{".elf", ".so", ".o"}, []string{"application/x-executable"}, [][]byte{[]byte("\x7fELF")}},
}

var knownExtensions = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range FileKinds {
		for _, e := range k.Extensions {
			m[e] = true
		}
	}
	return m
}()

// FilePolicy captures the settings relevant to upload validation.
type FilePolicy struct {
	AllowedFileTypes []string
}

func globMatch(pattern, value string) bool {
	var b strings.Builder
	b.WriteString("^")
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile("(?i)" + b.String())
	if err != nil {
		return false
	}
	return re.MatchString(value)
}

func matchAllowRule(rule, fileName, contentType string) bool {
	if rule == "*" || rule == "*/*" {
		return true
	}
	if strings.Contains(rule, "/") {
		return globMatch(rule, contentType)
	}
	ext := rule
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return strings.HasSuffix(fileName, strings.ToLower(ext))
}

func IsTypeAllowed(policy FilePolicy, fileName, contentType string) bool {
	allowed := policy.AllowedFileTypes
	if len(allowed) == 0 {
		allowed = []string{"*"}
	}
	for _, rule := range allowed {
		if rule == "*" || rule == "*/*" {
			return true
		}
	}
	name := strings.ToLower(strings.TrimSpace(fileName))
	ct := strings.ToLower(strings.TrimSpace(contentType))
	for _, rule := range allowed {
		if matchAllowRule(strings.ToLower(strings.TrimSpace(rule)), name, ct) {
			return true
		}
	}
	return false
}

func DetectFileKind(header []byte) *FileKind {
	if len(header) == 0 {
		return nil
	}
	if len(header) >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WEBP" {
		for i := range FileKinds {
			if FileKinds[i].Name == "webp" {
				return &FileKinds[i]
			}
		}
	}
	if len(header) >= 12 && string(header[4:8]) == "ftyp" {
		for i := range FileKinds {
			if FileKinds[i].Name == "mp4" {
				return &FileKinds[i]
			}
		}
	}
	var best *FileKind
	bestLen := 0
	for i := range FileKinds {
		for _, sig := range FileKinds[i].Signatures {
			if len(sig) > 0 && len(header) >= len(sig) && string(header[:len(sig)]) == string(sig) {
				if len(sig) > bestLen {
					bestLen = len(sig)
					best = &FileKinds[i]
				}
			}
		}
	}
	return best
}

func extOf(name string) string {
	return strings.ToLower(path.Ext(name))
}

func kindMatchesExt(k *FileKind, ext string) bool {
	for _, e := range k.Extensions {
		if e == ext {
			return true
		}
	}
	return false
}

func kindMatchesMIME(k *FileKind, mime string) bool {
	for _, m := range k.MIMEs {
		if m == mime {
			return true
		}
	}
	return false
}

// ValidateFileType validates the whitelist only. Returns (status, detail) on failure.
func ValidateFileType(policy FilePolicy, fileName, contentType string) (int, string) {
	if !IsTypeAllowed(policy, fileName, contentType) {
		return 403, "不允许上传该类型文件"
	}
	return 0, ""
}

// ValidateFileMagic validates whitelist + magic bytes. Returns (status, detail) on failure.
func ValidateFileMagic(policy FilePolicy, fileName, contentType string, header []byte) (int, string) {
	if st, msg := ValidateFileType(policy, fileName, contentType); st != 0 {
		return st, msg
	}
	if len(header) == 0 {
		return 0, ""
	}
	claimedExt := extOf(fileName)
	claimedMIME := strings.ToLower(strings.TrimSpace(contentType))
	detected := DetectFileKind(header)
	if knownExtensions[claimedExt] {
		if detected == nil || !kindMatchesExt(detected, claimedExt) {
			return 403, "文件内容与扩展名不匹配，疑似伪造类型"
		}
	}
	if claimedMIME != "" {
		knownMIME := false
		for i := range FileKinds {
			if kindMatchesMIME(&FileKinds[i], claimedMIME) {
				knownMIME = true
				break
			}
		}
		if knownMIME && (detected == nil || !kindMatchesMIME(detected, claimedMIME)) {
			return 403, "文件内容与 Content-Type 不匹配，疑似伪造类型"
		}
	}
	allowed := policy.AllowedFileTypes
	if detected != nil {
		unrestricted := false
		for _, r := range allowed {
			if r == "*" || r == "*/*" {
				unrestricted = true
			}
		}
		if !unrestricted {
			ok := false
			mimes := detected.MIMEs
			if len(mimes) == 0 {
				mimes = []string{""}
			}
			for _, ext := range detected.Extensions {
				for _, mime := range mimes {
					if IsTypeAllowed(policy, "file"+ext, mime) {
						ok = true
						break
					}
				}
				if ok {
					break
				}
			}
			if !ok {
				return 403, "不允许上传该类型文件"
			}
		}
	}
	return 0, ""
}

// Email -----------------------------------------------------------------------

var emailRe = regexp.MustCompile(`^[A-Za-z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$`)

func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func IsValidEmail(email string) bool { return len(email) <= 254 && emailRe.MatchString(email) }

// Outbound endpoint validation (SSRF) -----------------------------------------

var denyHostSuffixes = []string{".local", ".internal", ".lan", ".home.arpa", ".corp", ".localhost"}

var reservedCIDRs = func() []*net.IPNet {
	var out []*net.IPNet
	for _, raw := range []string{
		"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"255.255.255.255/32", "2001:db8::/32", "64:ff9b::/96",
	} {
		if _, n, err := net.ParseCIDR(raw); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

func deniedIP(ip net.IP) bool {
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || !ip.IsGlobalUnicast() {
		return true
	}
	for _, n := range reservedCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// parseShorthandIPv4 accepts inet_aton forms such as 127.1, 2130706433 and
// 0x7f.0.0.1 that libc resolvers treat as loopback addresses.
func parseShorthandIPv4(host string) net.IP {
	parts := strings.Split(host, ".")
	if len(parts) < 1 || len(parts) > 4 {
		return nil
	}
	nums := make([]uint64, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil
		}
		base := 10
		if strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X") {
			base, part = 16, part[2:]
			if part == "" {
				return nil
			}
		} else if len(part) > 1 && strings.HasPrefix(part, "0") {
			base, part = 8, part[1:]
		}
		v, err := strconv.ParseUint(part, base, 32)
		if err != nil {
			return nil
		}
		nums[i] = v
	}
	var value uint64
	for i := 0; i < len(nums)-1; i++ {
		if nums[i] > 0xff {
			return nil
		}
		value |= nums[i] << (8 * (3 - i))
	}
	lastBits := uint(8 * (5 - len(nums)))
	if lastBits < 32 && nums[len(nums)-1] >= 1<<lastBits {
		return nil
	}
	value |= nums[len(nums)-1]
	return net.IPv4(byte(value>>24), byte(value>>16), byte(value>>8), byte(value))
}

func hostDenied(host string) bool {
	h := strings.ToLower(strings.Trim(host, "[]"))
	if h == "localhost" {
		return true
	}
	for _, suffix := range denyHostSuffixes {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	if ip := net.ParseIP(h); ip != nil {
		return deniedIP(ip)
	}
	if ip := parseShorthandIPv4(h); ip != nil {
		return deniedIP(ip)
	}
	ips, err := net.LookupIP(h)
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if deniedIP(ip) {
			return true
		}
	}
	return false
}

func isProductionEnv() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
	return env == "production" || env == "prod"
}

func ValidateOutboundEndpoint(value string) (string, error) {
	endpoint := strings.TrimSpace(value)
	if endpoint == "" || !isProductionEnv() {
		return endpoint, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return "", fmt.Errorf("端点协议必须是 http(s)：%s", endpoint)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("端点缺少主机名：%s", endpoint)
	}
	if hostDenied(host) {
		return "", fmt.Errorf("端点不允许指向内网/保留地址：%s", endpoint)
	}
	return endpoint, nil
}

func ValidateOutboundHostname(value string) (string, error) {
	hostname := strings.TrimSpace(value)
	if hostname == "" || !isProductionEnv() {
		return hostname, nil
	}
	if strings.Contains(hostname, "://") || strings.Contains(hostname, "/") || strings.Contains(hostname, "@") {
		return "", fmt.Errorf("s3_hostname 应为裸主机名，不含协议、路径或 userinfo：%s", hostname)
	}
	var host string
	if strings.Contains(hostname, "[") {
		idx := strings.Index(hostname, "[")
		end := strings.Index(hostname[idx:], "]")
		if end < 0 {
			return "", fmt.Errorf("s3_hostname 格式不正确：%s", hostname)
		}
		end += idx
		host = hostname[idx+1 : end]
		rest := hostname[end+1:]
		if rest != "" && !strings.HasPrefix(rest, ":") {
			return "", fmt.Errorf("s3_hostname 的 IPv6 括号后只允许端口：%s", hostname)
		}
	} else if strings.Count(hostname, ":") == 1 {
		host = strings.SplitN(hostname, ":", 2)[0]
	} else {
		host = hostname
	}
	if host == "" || hostDenied(host) {
		return "", fmt.Errorf("端点不允许指向内网/保留地址：%s", hostname)
	}
	return hostname, nil
}
