package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/database"
	"github.com/qingyu-org/Share/internal/httpapi"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/security"
	"github.com/qingyu-org/Share/internal/service"
	"github.com/qingyu-org/Share/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "serve":
		if err := serve(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "reset-admin-password":
		return resetAdminPassword()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n用法: qingyu-share [serve|reset-admin-password]\n", command)
		return 2
	}
}

func resolveBaseDir() string {
	if v := strings.TrimSpace(os.Getenv("APP_BASE_DIR")); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	if _, serr := os.Stat(filepath.Join(cwd, "console")); serr == nil {
		return cwd
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if _, serr := os.Stat(filepath.Join(dir, "console")); serr == nil {
			return dir
		}
	}
	return cwd
}

func databasePath(baseDir string) string {
	if p := strings.TrimSpace(os.Getenv("DB_PATH")); p != "" {
		if !filepath.IsAbs(p) {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
		}
		return p
	}
	return filepath.Join(baseDir, "data", "filecodebox.db")
}

func redisEnvOverrides() map[string]any {
	overrides := map[string]any{}
	if raw, ok := os.LookupEnv("REDIS_URL"); ok {
		value := strings.TrimSpace(raw)
		if value != "" {
			overrides["redis_url"] = value
			if _, enabledSet := os.LookupEnv("REDIS_ENABLED"); !enabledSet {
				overrides["redis_enabled"] = 1
			}
		}
	}
	if raw, ok := os.LookupEnv("REDIS_ENABLED"); ok {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "1", "true", "yes", "on":
			overrides["redis_enabled"] = 1
		case "0", "false", "no", "off", "":
			overrides["redis_enabled"] = 0
		}
	}
	if raw, ok := os.LookupEnv("REDIS_PREFIX"); ok {
		if value := strings.TrimSpace(raw); value != "" {
			overrides["redis_prefix"] = value
		}
	}
	if raw, ok := os.LookupEnv("REDIS_TIMEOUT_SECONDS"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n > 0 {
			if n > 30 {
				n = 30
			}
			overrides["redis_timeout_seconds"] = n
		}
	}
	return overrides
}

func envInt(name string, def int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

func serve() error {
	logger.Configure()
	baseDir := resolveBaseDir()
	versionFile := filepath.Join(baseDir, "VERSION")
	appVersion, err := version.Load(versionFile)
	if err != nil {
		return err
	}
	dataRoot := filepath.Join(baseDir, "data")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	db, err := database.Open(databasePath(baseDir))
	if err != nil {
		return fmt.Errorf("数据库初始化失败: %w", err)
	}
	defer db.Close()
	if err := database.Migrate(db); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}

	cfg := config.NewSettings(nil)
	if overrides := redisEnvOverrides(); len(overrides) > 0 {
		cfg.SetEnvOverrides(overrides)
	}
	app := service.NewApp(db, cfg, appVersion, baseDir, dataRoot)
	logger.Infof("正在初始化应用...")
	ctx := context.Background()
	if err := app.Startup(ctx); err != nil {
		return fmt.Errorf("应用初始化失败: %w", err)
	}
	defer app.CloseStorage()

	stopTasks := app.StartBackgroundTasks(ctx)
	defer stopTasks()

	server := httpapi.NewServer(app, baseDir)
	host := strings.TrimSpace(os.Getenv("HOST"))
	if host == "" {
		host = cfg.String("server_host")
		if host == "" {
			host = "0.0.0.0"
		}
	}
	port := envInt("PORT", cfg.Int("server_port"))
	if port == 0 {
		port = 12345
	}
	if workers := envInt("WORKERS", cfg.Int("server_workers")); workers > 1 {
		logger.Warnf("WORKERS=%d：当前 Go 版本以单进程运行，进程内限流与写锁不跨进程；SQLite 部署建议保持 WORKERS=1", workers)
	}
	keepAlive := envInt("TIMEOUT_KEEP_ALIVE", 5)
	if keepAlive < 1 {
		keepAlive = 5
	}
	httpServer := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", host, port),
		Handler:           server,
		IdleTimeout:       time.Duration(keepAlive) * time.Second,
		ReadHeaderTimeout: 30 * time.Second,
	}
	logger.Infof("应用初始化完成")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case sig := <-sigCh:
		_ = sig
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("服务启动失败: %w", err)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	stopTasks()
	logger.Infof("应用已关闭")
	return nil
}

// ---- offline admin password recovery ---------------------------------------

func promptHidden(reader *bufio.Reader, label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		data, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(strings.TrimRight(line, "\n"), "\r"), nil
}

func resetAdminPassword() int {
	reader := bufio.NewReader(os.Stdin)
	first, err := promptHidden(reader, "新管理员密码（输入不回显）: ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "已取消")
		return 130
	}
	second, err := promptHidden(reader, "再次输入新管理员密码: ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "已取消")
		return 130
	}
	if first != second {
		fmt.Fprintln(os.Stderr, "重置失败: 两次输入的密码不一致")
		return 1
	}
	if len([]rune(first)) < 6 {
		fmt.Fprintln(os.Stderr, "重置失败: 密码至少需要 6 位")
		return 1
	}
	if len([]rune(first)) > 128 {
		fmt.Fprintln(os.Stderr, "重置失败: 密码不能超过 128 位")
		return 1
	}
	username, err := resetAdminPasswordOffline(first)
	if err != nil {
		fmt.Fprintf(os.Stderr, "重置失败: %v\n", err)
		return 1
	}
	fmt.Printf("管理员账号 %s 的密码已重置，现有登录会话已全部失效。\n", username)
	return 0
}

func resetAdminPasswordOffline(newPassword string) (string, error) {
	baseDir := resolveBaseDir()
	path := databasePath(baseDir)
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return "", errors.New("数据库文件不存在，请先启动服务完成初始化")
	}
	db, err := database.Open(path)
	if err != nil {
		return "", err
	}
	defer db.Close()
	var raw any
	err = db.QueryRow(`SELECT value FROM keyvalue WHERE key = 'settings' LIMIT 1`).Scan(&raw)
	if err != nil {
		return "", errors.New("系统尚未初始化或配置不存在，请先完成初始化")
	}
	var stored map[string]any
	switch v := raw.(type) {
	case []byte:
		if err := json.Unmarshal(v, &stored); err != nil {
			return "", errors.New("系统配置格式不正确")
		}
	case string:
		if err := json.Unmarshal([]byte(v), &stored); err != nil {
			return "", errors.New("系统配置格式不正确")
		}
	default:
		return "", errors.New("系统尚未初始化或配置不存在，请先完成初始化")
	}
	if stored == nil {
		return "", errors.New("系统尚未初始化或配置不存在，请先完成初始化")
	}
	minLength := int64(8)
	if v, ok := config.IntValue(stored["password_min_length"]); ok && v > 8 {
		minLength = v
	}
	if minLength < 6 {
		minLength = 6
	}
	if int64(len([]rune(newPassword))) < minLength {
		return "", fmt.Errorf("密码至少需要 %d 位", minLength)
	}
	if len([]rune(newPassword)) > 128 {
		return "", errors.New("密码不能超过 128 位")
	}
	stored["admin_token"] = security.HashPassword(newPassword)
	stored["jwt_secret"] = security.GenerateJWTSecret()
	payload, err := json.Marshal(stored)
	if err != nil {
		return "", err
	}
	if _, err := db.Exec(`UPDATE keyvalue SET value = ? WHERE key = 'settings'`, string(payload)); err != nil {
		return "", err
	}
	username := "admin"
	if v, ok := stored["admin_username"].(string); ok && strings.TrimSpace(v) != "" {
		username = v
	}
	return username, nil
}
