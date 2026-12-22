package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"strconv"
	"strings"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
)

var fileSizeUnits = map[string]int64{"KB": 1024, "MB": 1024 * 1024, "GB": 1024 * 1024 * 1024}
var saveTimeUnits = map[string]int64{"second": 1, "minute": 60, "hour": 3600, "day": 86400}
var expireStyleOptions = [][2]string{
	{"day", "按天"}, {"hour", "按小时"}, {"minute", "按分钟"}, {"count", "按取件次数"},
}

func formValue(data map[string]any, key, def string) string {
	v, ok := data[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case []any:
		if len(t) == 0 {
			return def
		}
		return formValue(map[string]any{key: t[len(t)-1]}, key, def)
	case []string:
		if len(t) == 0 {
			return def
		}
		return t[len(t)-1]
	default:
		return stringify(v)
	}
}

func stringify(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return trimFloat(v)
	}
}

func trimFloat(v any) string {
	switch t := v.(type) {
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	default:
		return ""
	}
}

func itoaInt(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func formList(data map[string]any, key string) []string {
	v, ok := data[key]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s := stringify(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if item != "" {
				out = append(out, item)
			}
		}
		return out
	default:
		if s := stringify(v); s != "" {
			return []string{s}
		}
		return nil
	}
}

func normalizeBoolField(data map[string]any, key string, def bool) bool {
	if _, ok := data[key]; !ok {
		return def
	}
	v := strings.ToLower(formValue(data, key, ""))
	return v == "1" || v == "true" || v == "on" || v == "yes"
}

func parseSetupInt(data map[string]any, key string, def int64, label string, minValue int64, maxValue *int64) (int64, error) {
	raw := strings.TrimSpace(formValue(data, key, itoaInt(def)))
	v, ok := parseInt64Strict(raw)
	if !ok {
		return 0, apperr.BadRequest(label + " 必须是整数")
	}
	if v < minValue {
		return 0, apperr.BadRequest(label + " 不能小于 " + itoaInt(minValue))
	}
	if maxValue != nil && v > *maxValue {
		return 0, apperr.BadRequest(label + " 不能大于 " + itoaInt(*maxValue))
	}
	return v, nil
}

func parseInt64Strict(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	neg := false
	i := 0
	if s[0] == '-' || s[0] == '+' {
		neg = s[0] == '-'
		i = 1
		if len(s) == 1 {
			return 0, false
		}
	}
	var n int64
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int64(s[i]-'0')
	}
	if neg {
		n = -n
	}
	return n, true
}

// ParseSetupOptions validates the first-run wizard options.
func (a *App) ParseSetupOptions(data map[string]any) (map[string]any, error) {
	unit := strings.ToUpper(formValue(data, "upload_size_unit", "MB"))
	unitFactor, ok := fileSizeUnits[unit]
	if !ok {
		return nil, apperr.BadRequest("文件大小单位不正确")
	}
	uploadSizeValue, err := parseSetupInt(data, "upload_size_value", 10, "文件大小限制", 1, nil)
	if err != nil {
		return nil, err
	}
	saveUnit := formValue(data, "save_time_unit", "day")
	saveFactor, ok := saveTimeUnits[saveUnit]
	if !ok {
		return nil, apperr.BadRequest("最长保存时间单位不正确")
	}
	saveTimeValue, err := parseSetupInt(data, "save_time_value", 7, "最长保存时间", 1, nil)
	if err != nil {
		return nil, err
	}
	maxSaveSeconds := saveTimeValue * saveFactor
	if maxSaveSeconds < 3600 || maxSaveSeconds > config.MaxSaveSecondsHard {
		return nil, apperr.BadRequest(fmt.Sprintf("最长保存时间必须在 1 小时到 %d 天之间", config.MaxSaveSecondsHard/86400))
	}
	validStyles := map[string]bool{"day": true, "hour": true, "minute": true, "count": true}
	styles := []string{}
	for _, s := range formList(data, "expire_style") {
		if validStyles[s] {
			styles = append(styles, s)
		}
	}
	if len(styles) == 0 {
		return nil, apperr.BadRequest("至少需要选择一种过期方式")
	}
	codeType := formValue(data, "code_generate_type", a.Cfg.String("code_generate_type"))
	if codeType != "number" && codeType != "secret" {
		return nil, apperr.BadRequest("提取码类型不正确")
	}
	allowedRaw := formValue(data, "allowed_file_types", "*")
	allowed := []string{}
	for _, item := range strings.Split(allowedRaw, ",") {
		if s := strings.TrimSpace(item); s != "" {
			allowed = append(allowed, s)
		}
	}
	if len(allowed) == 0 {
		allowed = []string{"*"}
	}
	errorCount, err := parseSetupInt(data, "error_count", a.Cfg.Int64("error_count"), "取件错误次数限制", 1, nil)
	if err != nil {
		return nil, err
	}
	errorMinute, err := parseSetupInt(data, "error_minute", a.Cfg.Int64("error_minute"), "取件错误检测窗口", 1, nil)
	if err != nil {
		return nil, err
	}
	loginCount, err := parseSetupInt(data, "login_count", a.Cfg.Int64("login_count"), "登录失败次数限制", 1, nil)
	if err != nil {
		return nil, err
	}
	loginMinute, err := parseSetupInt(data, "login_minute", a.Cfg.Int64("login_minute"), "登录失败检测窗口", 1, nil)
	if err != nil {
		return nil, err
	}
	uploadCount, err := parseSetupInt(data, "upload_count", a.Cfg.Int64("upload_count"), "上传次数限制", 1, nil)
	if err != nil {
		return nil, err
	}
	uploadMinute, err := parseSetupInt(data, "upload_minute", a.Cfg.Int64("upload_minute"), "上传检测窗口", 1, nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"allowed_file_types": allowed,
		"code_generate_type": codeType,
		"enable_chunk":       boolToInt(normalizeBoolField(data, "enable_chunk", false)),
		"error_count":        errorCount,
		"error_minute":       errorMinute,
		"login_count":        loginCount,
		"login_minute":       loginMinute,
		"expire_style":       styles,
		"max_save_seconds":   maxSaveSeconds,
		"open_upload":        boolToInt(normalizeBoolField(data, "open_upload", true)),
		"upload_count":       uploadCount,
		"upload_minute":      uploadMinute,
		"upload_size":        uploadSizeValue * unitFactor,
	}, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

type setupPageData struct {
	SiteName            string
	AdminUsername       string
	AllowedTypes        string
	UploadSizeValue     string
	UploadCount         string
	UploadMinute        string
	OpenUploadChecked   string
	ChunkChecked        string
	ErrorCount          string
	ErrorMinute         string
	LoginCount          string
	LoginMinute         string
	SaveTimeValue       string
	SizeUnitOptions     template.HTML
	SaveTimeUnitOptions template.HTML
	CodeTypeOptions     template.HTML
	ExpireStyleInputs   template.HTML
	ErrorBlock          template.HTML
}

func buildSetupPage(a *App, errMsg string, form map[string]any) (string, error) {
	if form == nil {
		form = map[string]any{}
	}
	uploadUnit := strings.ToUpper(formValue(form, "upload_size_unit", "MB"))
	saveUnit := formValue(form, "save_time_unit", "day")
	codeType := formValue(form, "code_generate_type", a.Cfg.String("code_generate_type"))
	selectedStyles := formList(form, "expire_style")
	if len(selectedStyles) == 0 {
		selectedStyles = a.Cfg.EffectiveExpireStyles()
	}
	styleSet := map[string]bool{}
	for _, s := range selectedStyles {
		styleSet[s] = true
	}
	var styleInputs strings.Builder
	for i, pair := range expireStyleOptions {
		if i > 0 {
			styleInputs.WriteString("\n        ")
		}
		checked := ""
		if styleSet[pair[0]] {
			checked = " checked"
		}
		styleInputs.WriteString(`<label class="check"><input type="checkbox" name="expire_style" value="` + pair[0] + `"` + checked + `> ` + pair[1] + `</label>`)
	}
	var sizeOpts strings.Builder
	for i, u := range []string{"KB", "MB", "GB"} {
		if i > 0 {
			sizeOpts.WriteString("\n")
		}
		sel := ""
		if u == uploadUnit {
			sel = " selected"
		}
		sizeOpts.WriteString(`<option value="` + u + `"` + sel + `>` + u + `</option>`)
	}
	var saveOpts strings.Builder
	for i, pair := range [][2]string{{"second", "秒"}, {"minute", "分钟"}, {"hour", "小时"}, {"day", "天"}} {
		if i > 0 {
			saveOpts.WriteString("\n")
		}
		sel := ""
		if pair[0] == saveUnit {
			sel = " selected"
		}
		saveOpts.WriteString(`<option value="` + pair[0] + `"` + sel + `>` + pair[1] + `</option>`)
	}
	var codeOpts strings.Builder
	for i, pair := range [][2]string{{"number", "数字"}, {"secret", "随机字符"}} {
		if i > 0 {
			codeOpts.WriteString("\n")
		}
		sel := ""
		if pair[0] == codeType {
			sel = " selected"
		}
		codeOpts.WriteString(`<option value="` + pair[0] + `"` + sel + `>` + pair[1] + `</option>`)
	}
	checked := func(b bool) string {
		if b {
			return " checked"
		}
		return ""
	}
	errorBlock := ""
	if errMsg != "" {
		errorBlock = `<div class="alert" role="alert">` + template.HTMLEscapeString(errMsg) + `</div>`
	}
	data := setupPageData{
		SiteName:            formValue(form, "site_name", a.Cfg.String("name")),
		AdminUsername:       formValue(form, "admin_username", "admin"),
		AllowedTypes:        formValue(form, "allowed_file_types", "*"),
		UploadSizeValue:     formValue(form, "upload_size_value", "10"),
		UploadCount:         formValue(form, "upload_count", itoaInt(a.Cfg.Int64("upload_count"))),
		UploadMinute:        formValue(form, "upload_minute", itoaInt(a.Cfg.Int64("upload_minute"))),
		OpenUploadChecked:   checked(normalizeBoolField(form, "open_upload", false)),
		ChunkChecked:        checked(normalizeBoolField(form, "enable_chunk", false)),
		ErrorCount:          formValue(form, "error_count", itoaInt(a.Cfg.Int64("error_count"))),
		ErrorMinute:         formValue(form, "error_minute", itoaInt(a.Cfg.Int64("error_minute"))),
		LoginCount:          formValue(form, "login_count", itoaInt(a.Cfg.Int64("login_count"))),
		LoginMinute:         formValue(form, "login_minute", itoaInt(a.Cfg.Int64("login_minute"))),
		SaveTimeValue:       formValue(form, "save_time_value", "7"),
		SizeUnitOptions:     trustedSetupHTML(sizeOpts.String()),
		SaveTimeUnitOptions: trustedSetupHTML(saveOpts.String()),
		CodeTypeOptions:     trustedSetupHTML(codeOpts.String()),
		ExpireStyleInputs:   trustedSetupHTML(styleInputs.String()),
		ErrorBlock:          trustedSetupHTML(errorBlock),
	}
	tpl, err := template.New("setup").Parse(setupPageTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// SetupPageHTML renders the first-run page.
func (a *App) SetupPageHTML(errMsg string, form map[string]any) (string, error) {
	return buildSetupPage(a, errMsg, form)
}

func (a *App) SetupSuccessHTML(adminUsername string) string {
	username := strings.TrimSpace(adminUsername)
	if username == "" {
		username = a.Cfg.AdminUsername()
	}
	return strings.ReplaceAll(setupSuccessPage, "__ADMIN_USERNAME__", html.EscapeString(username))
}

// ReadSetupPayload parses either JSON or urlencoded setup submissions.
func ReadSetupPayload(contentType string, body []byte) (map[string]any, error) {
	if strings.Contains(strings.ToLower(contentType), "application/json") {
		var data map[string]any
		if err := json.Unmarshal(body, &data); err != nil {
			return nil, err
		}
		if data == nil {
			data = map[string]any{}
		}
		return data, nil
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for key, list := range values {
		nonEmpty := make([]string, 0, len(list))
		for _, v := range list {
			if v != "" {
				nonEmpty = append(nonEmpty, v)
			}
		}
		if len(nonEmpty) == 0 {
			continue
		}
		if len(nonEmpty) > 1 {
			items := make([]any, len(nonEmpty))
			for i, v := range nonEmpty {
				items[i] = v
			}
			out[key] = items
		} else {
			out[key] = nonEmpty[0]
		}
	}
	return out, nil
}

// SubmitSetup validates and applies the first-run setup form.
func (a *App) SubmitSetup(ctx context.Context, data map[string]any) error {
	adminPassword := formValue(data, "admin_password", "")
	confirmPassword := formValue(data, "confirm_password", "")
	siteName := formValue(data, "site_name", "")
	adminUsername := formValue(data, "admin_username", "admin")
	if adminUsername == "" {
		adminUsername = "admin"
	}
	if adminPassword != confirmPassword {
		return apperr.BadRequest("两次输入的管理员密码不一致")
	}
	options, err := a.ParseSetupOptions(data)
	if err != nil {
		return err
	}
	return a.InitializeSystem(ctx, adminPassword, siteName, options, adminUsername)
}

// trustedSetupHTML marks markup built from fixed local option lists or escaped
// error messages as safe for the setup template.
//
//nolint:gosec // G203: markup is not user-controlled.
func trustedSetupHTML(s string) template.HTML { return template.HTML(s) }
