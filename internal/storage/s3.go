package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // S3 signature v2 compatibility requires SHA-1.
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
)

type S3 struct {
	endpoint        *url.URL
	bucket          string
	accessKey       string
	secretKey       string
	sessionToken    string
	region          string
	signature       string
	addressingStyle string
	proxy           bool
	client          *http.Client
	proxyURL        func(string) string
}

func NewS3(settings *config.Settings, proxyURL func(string) string) *S3 {
	endpointStr := strings.TrimSpace(settings.String("s3_endpoint_url"))
	if endpointStr == "" {
		host := strings.TrimSpace(settings.String("s3_hostname"))
		endpointStr = "https://" + host
	}
	u, err := url.Parse(endpointStr)
	if err != nil || u.Host == "" {
		u = &url.URL{Scheme: "https", Host: strings.TrimSpace(settings.String("s3_hostname"))}
	}
	s := &S3{
		endpoint:        u,
		bucket:          settings.String("s3_bucket_name"),
		accessKey:       settings.String("s3_access_key_id"),
		secretKey:       settings.String("s3_secret_access_key"),
		sessionToken:    settings.String("aws_session_token"),
		region:          settings.String("s3_region_name"),
		signature:       strings.ToLower(settings.String("s3_signature_version")),
		addressingStyle: strings.ToLower(settings.String("s3_addressing_style")),
		proxy:           settings.Bool("s3_proxy"),
		client:          &http.Client{Timeout: 120 * time.Second},
		proxyURL:        proxyURL,
	}
	if s.region == "" {
		s.region = "auto"
	}
	if s.signature == "" {
		s.signature = "s3v2"
	}
	if s.addressingStyle == "" {
		s.addressingStyle = "auto"
	}
	return s
}

func awsEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else if c == '/' && !encodeSlash {
			b.WriteByte('/')
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (s *S3) virtualHosted() bool {
	switch s.addressingStyle {
	case "virtual":
		return true
	case "path":
		return false
	default:
		return strings.HasSuffix(strings.ToLower(s.endpoint.Hostname()), "amazonaws.com")
	}
}

func (s *S3) objectURL(key string) *url.URL {
	u := *s.endpoint
	basePath := strings.TrimRight(s.endpoint.Path, "/")
	keyEnc := awsEncode(strings.TrimLeft(key, "/"), false)
	if s.virtualHosted() {
		u.Host = s.bucket + "." + s.endpoint.Host
		u.Path = basePath + "/" + strings.TrimLeft(key, "/")
		u.RawPath = basePath + "/" + keyEnc
	} else {
		u.Path = basePath + "/" + s.bucket + "/" + strings.TrimLeft(key, "/")
		u.RawPath = basePath + "/" + awsEncode(s.bucket, true) + "/" + keyEnc
	}
	u.RawQuery = ""
	return &u
}

func (s *S3) bucketURL() *url.URL {
	u := *s.endpoint
	basePath := strings.TrimRight(s.endpoint.Path, "/")
	if s.virtualHosted() {
		u.Host = s.bucket + "." + s.endpoint.Host
		u.Path = basePath + "/"
		u.RawPath = basePath + "/"
	} else {
		u.Path = basePath + "/" + s.bucket
		u.RawPath = basePath + "/" + awsEncode(s.bucket, true)
	}
	u.RawQuery = ""
	return &u
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type s3Request struct {
	method      string
	key         string // empty means bucket-level
	bucketLevel bool
	query       url.Values
	headers     map[string]string
	body        []byte
	bodyFile    string
	bodySize    int64
	payloadHash string
}

func (s *S3) doRequest(ctx context.Context, r s3Request) (*http.Response, error) {
	var base *url.URL
	if r.bucketLevel {
		base = s.bucketURL()
	} else {
		base = s.objectURL(r.key)
	}
	q := url.Values{}
	for k, vals := range r.query {
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	base.RawQuery = q.Encode()

	var body io.Reader
	var length int64
	if r.bodyFile != "" {
		f, err := os.Open(r.bodyFile)
		if err != nil {
			return nil, err
		}
		body = f
		length = r.bodySize
	} else if r.body != nil {
		body = bytes.NewReader(r.body)
		length = int64(len(r.body))
	}
	req, err := http.NewRequestWithContext(ctx, r.method, base.String(), body)
	if err != nil {
		return nil, err
	}
	if r.bodyFile != "" {
		// NewRequest cannot infer length from *os.File; close happens via transport.
		req.ContentLength = length
	} else if r.body != nil {
		req.ContentLength = length
	}
	for k, v := range r.headers {
		req.Header.Set(k, v)
	}
	payloadHash := r.payloadHash
	if payloadHash == "" {
		if r.body != nil {
			payloadHash = sha256HexBytes(r.body)
		} else if r.bodyFile != "" {
			payloadHash = r.headers["x-amz-content-sha256"]
			if payloadHash == "" {
				payloadHash = "UNSIGNED-PAYLOAD"
			}
		} else {
			payloadHash = sha256HexBytes(nil)
		}
	}
	now := time.Now().UTC()
	if s.signature == "s3v4" || s.signature == "v4" {
		s.signV4(req, payloadHash, now)
	} else {
		s.signV2(req, now)
	}
	return s.client.Do(req)
}

func (s *S3) signV2(req *http.Request, now time.Time) {
	date := now.Format(http.TimeFormat)
	req.Header.Set("Date", date)
	contentMD5 := req.Header.Get("Content-MD5")
	contentType := req.Header.Get("Content-Type")
	canonicalAmz := ""
	var amzKeys []string
	for k := range req.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-amz-") {
			amzKeys = append(amzKeys, lk)
		}
	}
	sort.Strings(amzKeys)
	for _, k := range amzKeys {
		canonicalAmz += k + ":" + strings.TrimSpace(req.Header.Get(k)) + "\n"
	}
	resource := "/" + s.bucket + "/" + strings.TrimLeft(req.URL.Path, "/")
	if s.virtualHosted() {
		resource = "/" + s.bucket + "/" + strings.TrimLeft(req.URL.Path, "/")
	} else {
		prefix := "/" + s.bucket
		p := req.URL.Path
		if idx := strings.Index(p, prefix); idx >= 0 {
			resource = p[idx:]
		}
	}
	if req.URL.RawQuery != "" {
		resource += "?" + req.URL.RawQuery
	}
	stringToSign := req.Method + "\n" + contentMD5 + "\n" + contentType + "\n" + date + "\n" + canonicalAmz + resource
	mac := hmac.New(sha1.New, []byte(s.secretKey)) //nolint:gosec // S3 signature v2 compatibility requires SHA-1.
	mac.Write([]byte(stringToSign))
	req.Header.Set("Authorization", "AWS "+s.accessKey+":"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
}

func (s *S3) signV4(req *http.Request, payloadHash string, now time.Time) {
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	if s.sessionToken != "" {
		req.Header.Set("x-amz-security-token", s.sessionToken)
	}
	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	query := req.URL.Query()
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var qparts []string
	for _, k := range keys {
		vals := append([]string(nil), query[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			qparts = append(qparts, awsEncode(k, true)+"="+awsEncode(v, true))
		}
	}
	canonicalQuery := strings.Join(qparts, "&")
	headerNames := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	if s.sessionToken != "" {
		headerNames = append(headerNames, "x-amz-security-token")
	}
	sort.Strings(headerNames)
	var canonicalHeaders strings.Builder
	for _, h := range headerNames {
		var v string
		if h == "host" {
			v = req.Host
			if v == "" {
				v = req.URL.Host
			}
		} else {
			v = req.Header.Get(h)
		}
		canonicalHeaders.WriteString(h + ":" + strings.TrimSpace(v) + "\n")
	}
	signedHeaders := strings.Join(headerNames, ";")
	canonicalRequest := req.Method + "\n" + canonicalURI + "\n" + canonicalQuery + "\n" + canonicalHeaders.String() + "\n" + signedHeaders + "\n" + payloadHash
	scope := dateStamp + "/" + s.region + "/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256HexBytes([]byte(canonicalRequest))
	kDate := hmacSHA256([]byte("AWS4"+s.secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, s.region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.accessKey+"/"+scope+", SignedHeaders="+signedHeaders+", Signature="+signature)
}

func (s *S3) presignURL(method, key string, expiresIn int) (string, error) {
	u := s.objectURL(key)
	now := time.Now().UTC()
	if s.signature == "s3v4" || s.signature == "v4" {
		amzDate := now.Format("20060102T150405Z")
		dateStamp := now.Format("20060102")
		scope := dateStamp + "/" + s.region + "/s3/aws4_request"
		q := url.Values{}
		q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
		q.Set("X-Amz-Credential", s.accessKey+"/"+scope)
		q.Set("X-Amz-Date", amzDate)
		q.Set("X-Amz-Expires", strconv.Itoa(expiresIn))
		q.Set("X-Amz-SignedHeaders", "host")
		if s.sessionToken != "" {
			q.Set("X-Amz-Security-Token", s.sessionToken)
		}
		u.RawQuery = q.Encode()
		canonicalURI := u.EscapedPath()
		canonicalQuery := u.RawQuery
		host := u.Host
		canonicalRequest := method + "\n" + canonicalURI + "\n" + canonicalQuery + "\nhost:" + host + "\n\nhost\nUNSIGNED-PAYLOAD"
		stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256HexBytes([]byte(canonicalRequest))
		kDate := hmacSHA256([]byte("AWS4"+s.secretKey), dateStamp)
		kRegion := hmacSHA256(kDate, s.region)
		kService := hmacSHA256(kRegion, "s3")
		kSigning := hmacSHA256(kService, "aws4_request")
		sig := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))
		u.RawQuery = canonicalQuery + "&X-Amz-Signature=" + sig
		return u.String(), nil
	}
	expires := strconv.FormatInt(now.Add(time.Duration(expiresIn)*time.Second).Unix(), 10)
	resource := "/" + s.bucket + "/" + strings.TrimLeft(key, "/")
	stringToSign := method + "\n\n\n" + expires + "\n" + resource
	mac := hmac.New(sha1.New, []byte(s.secretKey)) //nolint:gosec // S3 signature v2 compatibility requires SHA-1.
	mac.Write([]byte(stringToSign))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	q := url.Values{}
	q.Set("AWSAccessKeyId", s.accessKey)
	q.Set("Expires", expires)
	q.Set("Signature", sig)
	if s.sessionToken != "" {
		q.Set("x-amz-security-token", s.sessionToken)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (s *S3) readError(resp *http.Response) (int, string) {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	code := ""
	var parsed struct {
		Code string `xml:"Code"`
		Msg  string `xml:"Message"`
	}
	if xml.Unmarshal(body, &parsed) == nil {
		code = parsed.Code
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		text = resp.Status
	}
	return resp.StatusCode, code + " " + text
}

func (s *S3) SaveFile(ctx context.Context, r io.Reader, savePath, contentType string) error {
	tmp, err := os.CreateTemp("", "fcb-s3-upload-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	hasher := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, hasher), readerWithContext(ctx, r))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	resp, err := s.doRequest(ctx, s3Request{
		method: http.MethodPut, key: savePath, bodyFile: tmpName, bodySize: size,
		headers: map[string]string{"Content-Type": contentType, "x-amz-content-sha256": hex.EncodeToString(hasher.Sum(nil))},
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		st, msg := s.readError(resp)
		return apperr.New(st, "S3 上传失败: "+truncateString(msg, 200))
	}
	return nil
}

func (s *S3) DeleteFile(ctx context.Context, ref FileRef) error {
	resp, err := s.doRequest(ctx, s3Request{method: http.MethodDelete, key: ref.Key()})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return apperr.NotFound("文件已过期删除")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		st, msg := s.readError(resp)
		return apperr.New(st, "S3 删除失败: "+truncateString(msg, 200))
	}
	return nil
}

func (s *S3) GetFileURL(ctx context.Context, ref FileRef) (string, error) {
	if ref.Prefix == "文本分享" {
		return ref.Text, nil
	}
	if s.proxy {
		return s.proxyURL(ref.Code), nil
	}
	return s.presignURL(http.MethodGet, ref.Key(), 3600)
}

func (s *S3) GetFileResponse(ctx context.Context, ref FileRef) (*Download, error) {
	key := ref.Key()
	filename := ref.Prefix + ref.Suffix
	var contentLength *int64
	resp, err := s.doRequest(ctx, s3Request{method: http.MethodHead, key: key})
	if err != nil {
		return nil, apperr.Unavailable("服务代理下载异常，请稍后再试")
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, apperr.NotFound("文件已过期删除")
	}
	if resp.StatusCode == 200 {
		if cl := resp.Header.Get("Content-Length"); cl != "" {
			if n, err := strconv.ParseInt(cl, 10, 64); err == nil {
				contentLength = &n
			}
		}
	}
	link, err := s.presignURL(http.MethodGet, key, 3600)
	if err != nil {
		return nil, apperr.Unavailable("服务代理下载异常，请稍后再试")
	}
	headers := BuildAttachmentHeaders(filename, contentLength)
	stream := func() (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, link, nil)
		if err != nil {
			return nil, err
		}
		gresp, err := s.client.Do(req)
		if err != nil {
			return nil, apperr.Unavailable("服务代理下载异常，请稍后再试")
		}
		if gresp.StatusCode != 200 {
			_ = gresp.Body.Close()
			return nil, apperr.New(gresp.StatusCode, fmt.Sprintf("从S3获取文件失败: %d", gresp.StatusCode))
		}
		return gresp.Body, nil
	}
	return &Download{Filename: filename, Headers: headers, MediaType: "application/octet-stream", Stream: stream}, nil
}

func (s *S3) SaveChunk(ctx context.Context, uploadID string, index int, data []byte, hash, savePath string) error {
	key := chunkPath(savePath, uploadID, index)
	resp, err := s.doRequest(ctx, s3Request{
		method: http.MethodPut, key: key, body: data,
		headers: map[string]string{
			"x-amz-meta-chunk-hash":  hash,
			"x-amz-meta-chunk-index": strconv.Itoa(index),
			"Content-Type":           "application/octet-stream",
		},
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		st, msg := s.readError(resp)
		return apperr.New(st, "S3 分片上传失败: "+truncateString(msg, 200))
	}
	return nil
}

func (s *S3) SaveChunkStream(ctx context.Context, uploadID string, index int, r io.Reader, size int64, hash, savePath string) error {
	data, err := io.ReadAll(io.LimitReader(r, size+1))
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return fmt.Errorf("分片大小不符: 预期 %d 字节，实际 %d 字节", size, len(data))
	}
	return s.SaveChunk(ctx, uploadID, index, data, hash, savePath)
}

func (s *S3) getObjectBytes(ctx context.Context, key string) ([]byte, int, error) {
	resp, err := s.doRequest(ctx, s3Request{method: http.MethodGet, key: key})
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	return data, resp.StatusCode, err
}

func (s *S3) MergeChunks(ctx context.Context, uploadID string, total int, chunkSize int64, savePath string, records map[int]ChunkRecord) (string, string, error) {
	// Initiate multipart upload.
	resp, err := s.doRequest(ctx, s3Request{method: http.MethodPost, key: savePath, query: url.Values{"uploads": {""}}, headers: map[string]string{"Content-Type": "application/octet-stream"}})
	if err != nil {
		return "", "", err
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("创建分片上传失败: HTTP %d %s", resp.StatusCode, truncateString(string(body), 200))
	}
	var initResp struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.Unmarshal(body, &initResp); err != nil || initResp.UploadID == "" {
		return "", "", fmt.Errorf("无法解析 S3 分片上传 ID")
	}
	uploadIDMP := initResp.UploadID
	abort := func() {
		r, err := s.doRequest(context.Background(), s3Request{method: http.MethodDelete, key: savePath, query: url.Values{"uploadId": {uploadIDMP}}})
		if err == nil {
			_ = r.Body.Close()
		}
	}
	whole := sha256.New()
	var partBuffer []byte
	var parts []struct {
		Number int
		ETag   string
	}
	flush := func() error {
		if len(partBuffer) == 0 {
			return nil
		}
		num := len(parts) + 1
		presp, err := s.doRequest(ctx, s3Request{
			method: http.MethodPut, key: savePath, body: partBuffer,
			query: url.Values{"partNumber": {strconv.Itoa(num)}, "uploadId": {uploadIDMP}},
		})
		if err != nil {
			return err
		}
		pbody, _ := io.ReadAll(presp.Body)
		_ = presp.Body.Close()
		if presp.StatusCode < 200 || presp.StatusCode >= 300 {
			return fmt.Errorf("上传分片失败: HTTP %d %s", presp.StatusCode, truncateString(string(pbody), 200))
		}
		etag := presp.Header.Get("ETag")
		if etag == "" {
			var up struct {
				ETag string `xml:"ETag"`
			}
			if xml.Unmarshal(pbody, &up) == nil {
				etag = up.ETag
			}
		}
		parts = append(parts, struct {
			Number int
			ETag   string
		}{num, etag})
		partBuffer = partBuffer[:0]
		return nil
	}
	for i := 0; i < total; i++ {
		rec, ok := records[i]
		if !ok {
			abort()
			return "", "", fmt.Errorf("分片%d记录不存在", i)
		}
		key := chunkPath(savePath, uploadID, i)
		data, _, err := s.getObjectBytes(ctx, key)
		if err != nil {
			abort()
			return "", "", fmt.Errorf("分片%d文件不存在: %w", i, err)
		}
		if err := VerifyChunk(i, rec, data, whole); err != nil {
			abort()
			return "", "", err
		}
		partBuffer = append(partBuffer, data...)
		if len(partBuffer) >= S3MinMultipartPartSize {
			if err := flush(); err != nil {
				abort()
				return "", "", err
			}
		}
	}
	if err := flush(); err != nil {
		abort()
		return "", "", err
	}
	var xmlBody strings.Builder
	xmlBody.WriteString("<CompleteMultipartUpload>")
	for _, p := range parts {
		fmt.Fprintf(&xmlBody, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", p.Number, xmlEscape(p.ETag))
	}
	xmlBody.WriteString("</CompleteMultipartUpload>")
	cresp, err := s.doRequest(ctx, s3Request{
		method: http.MethodPost, key: savePath, body: []byte(xmlBody.String()),
		query:   url.Values{"uploadId": {uploadIDMP}},
		headers: map[string]string{"Content-Type": "application/xml"},
	})
	if err != nil {
		abort()
		return "", "", err
	}
	cbody, _ := io.ReadAll(cresp.Body)
	_ = cresp.Body.Close()
	if cresp.StatusCode < 200 || cresp.StatusCode >= 300 {
		abort()
		return "", "", fmt.Errorf("完成分片上传失败: HTTP %d %s", cresp.StatusCode, truncateString(string(cbody), 200))
	}
	return savePath, hex.EncodeToString(whole.Sum(nil)), nil
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (s *S3) listKeys(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.doRequest(ctx, s3Request{method: http.MethodGet, bucketLevel: true, query: q})
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("S3 list failed: HTTP %d %s", resp.StatusCode, truncateString(string(body), 200))
		}
		var parsed struct {
			Contents []struct {
				Key string `xml:"Key"`
			} `xml:"Contents"`
			IsTruncated           bool   `xml:"IsTruncated"`
			NextContinuationToken string `xml:"NextContinuationToken"`
		}
		if err := xml.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		for _, c := range parsed.Contents {
			keys = append(keys, c.Key)
		}
		if !parsed.IsTruncated || parsed.NextContinuationToken == "" {
			break
		}
		token = parsed.NextContinuationToken
	}
	return keys, nil
}

func (s *S3) CleanChunks(ctx context.Context, uploadID, savePath string) error {
	prefix := chunkDir(savePath, uploadID) + "/"
	keys, err := s.listKeys(ctx, prefix)
	if err != nil {
		return err
	}
	for _, key := range keys {
		resp, err := s.doRequest(ctx, s3Request{method: http.MethodDelete, key: key})
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("S3 删除分片失败: HTTP %d", resp.StatusCode)
		}
	}
	return nil
}

func (s *S3) GeneratePresignedUploadURL(ctx context.Context, savePath string, expiresIn int) (string, error) {
	return s.presignURL(http.MethodPut, savePath, expiresIn)
}

func (s *S3) FileExists(ctx context.Context, savePath string) (bool, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		resp, err := s.doRequest(ctx, s3Request{method: http.MethodHead, key: savePath})
		if err != nil {
			lastErr = err
		} else {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				return true, nil
			}
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 200 * time.Millisecond):
			}
		}
	}
	keys, err := s.listKeys(ctx, savePath)
	if err == nil {
		for _, key := range keys {
			if key == savePath {
				return true, nil
			}
		}
	} else {
		lastErr = err
	}
	_ = lastErr
	return false, nil
}

func (s *S3) GetFileSize(ctx context.Context, savePath string) (*int64, error) {
	resp, err := s.doRequest(ctx, s3Request{method: http.MethodHead, key: savePath})
	if err != nil {
		return nil, apperr.New(502, "无法确认 S3 对象大小，请稍后重试")
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, apperr.New(502, "无法确认 S3 对象大小，请稍后重试")
	}
	cl := resp.Header.Get("Content-Length")
	if cl == "" {
		return nil, apperr.New(502, "S3 未返回对象大小")
	}
	n, err := strconv.ParseInt(cl, 10, 64)
	if err != nil {
		return nil, apperr.New(502, "无法确认 S3 对象大小，请稍后重试")
	}
	return &n, nil
}
