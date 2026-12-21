package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/storage"
)

// StartBackgroundTasks launches the periodic maintenance loops and returns a
// cancel function that stops them and waits for completion.
func (a *App) StartBackgroundTasks(parent context.Context) context.CancelFunc {
	ctx, cancel := context.WithCancel(parent)
	loops := []struct {
		name string
		run  func(context.Context)
		wait time.Duration
	}{
		{"expire", a.taskExpireFiles, 600 * time.Second},
		{"chunks", a.taskCleanIncompleteUploads, 3600 * time.Second},
		{"presign", a.taskCleanExpiredPresign, 900 * time.Second},
		{"accounts", a.taskCleanAccountData, 3600 * time.Second},
	}
	done := make(chan struct{}, len(loops))
	for _, loop := range loops {
		go func(l struct {
			name string
			run  func(context.Context)
			wait time.Duration
		}) {
			defer func() { done <- struct{}{} }()
			for {
				l.run(ctx)
				select {
				case <-ctx.Done():
					return
				case <-time.After(l.wait):
				}
			}
		}(loop)
	}
	go a.IP.EnsureXDB(ctx)
	return func() {
		cancel()
		for range loops {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				return
			}
		}
	}
}

func (a *App) taskExpireFiles(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("过期文件清理任务异常: %v", r)
		}
	}()
	_ = a.RefreshSettings(ctx, false)
	if a.Cfg.String("file_storage") == "" || a.Cfg.String("file_storage") == "local" {
		base := filepath.Join(a.DataRoot, "share", "data")
		_ = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			entries, rerr := os.ReadDir(p)
			if rerr == nil && len(entries) == 0 {
				//nolint:gosec // WalkDir skips symlinked directories and p is under DataRoot/share/data.
				_ = os.Remove(p)
			}
			return nil
		})
	}
	for _, name := range []string{"error", "metadata", "upload"} {
		a.Limiter(name).RemoveExpired()
	}
	now := repo.Now()
	if reservations, err := a.Store.ListExpiredReservations(now); err == nil {
		for _, res := range reservations {
			token := res.Token
			if strings.HasPrefix(token, "presign:") {
				uid := strings.TrimPrefix(token, "presign:")
				if s, _ := a.Store.GetPresignSession(uid); s != nil {
					continue
				}
			} else if strings.HasPrefix(token, "chunk:") {
				uid := strings.TrimPrefix(token, "chunk:")
				if s, _ := a.Store.GetUploadSession(uid); s != nil {
					continue
				}
			}
			_ = a.Store.DeleteReservationByID(res.ID)
		}
	}
	st, err := a.Storage()
	if err != nil {
		logger.Errorf("过期文件清理：初始化存储失败: %v", err)
		return
	}
	files, err := a.Store.ExpiredFiles(now)
	if err != nil {
		logger.Errorf("查询过期文件失败: %v", err)
		return
	}
	for _, fc := range files {
		if !shouldSkipStorageDelete(fc) {
			if err := a.DeleteStoredObject(st, storedFileOf(fc)); err != nil {
				logger.Errorf("删除过期文件失败 code=%s: %v", fc.Code, err)
				continue
			}
		}
		if err := a.Store.DeleteFileCode(fc.ID); err != nil {
			logger.Errorf("删除记录失败 code=%s: %v", fc.Code, err)
		}
	}
}

func (a *App) taskCleanIncompleteUploads(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("清理未完成上传任务异常: %v", r)
		}
	}()
	_ = a.RefreshSettings(ctx, false)
	st, err := a.Storage()
	if err != nil {
		logger.Errorf("清理未完成上传：初始化存储失败: %v", err)
		return
	}
	hours := a.Cfg.Int64("chunk_expire_hours")
	if hours < 1 {
		hours = 24
	}
	cutoff := repo.Now().Add(-time.Duration(hours) * time.Hour)
	sessions, err := a.Store.ListExpiredUploadSessions(cutoff)
	if err != nil {
		logger.Errorf("清理未完成上传：查询会话失败: %v", err)
		return
	}
	for _, session := range sessions {
		savePath := ""
		if session.SavePath != nil {
			savePath = *session.SavePath
		}
		if savePath == "" {
			_, _, _, _, savePath = a.BuildFilePath(session.FileName, session.UploadID)
		}
		existing, _ := a.Store.GetFileByUploadID(session.UploadID)
		if existing == nil && savePath != "" {
			finalPath := parentDirPosix(savePath)
			finalName := pathBasePosix(savePath)
			if finalName != "" {
				if err := a.DeleteStoredObject(st, storage.FileRef{FilePath: finalPath, UUIDFileName: finalName}); err != nil {
					logger.Errorf("清理分片文件失败 upload_id=%s: %v", session.UploadID, err)
					continue
				}
			}
		}
		if err := st.CleanChunks(ctx, session.UploadID, savePath); err != nil {
			logger.Errorf("清理分片文件失败 upload_id=%s: %v", session.UploadID, err)
			continue
		}
		if err := a.Store.DeleteUploadChunks(session.UploadID); err != nil {
			logger.Errorf("删除分片记录失败 upload_id=%s: %v", session.UploadID, err)
			continue
		}
		_ = a.Store.ReleaseStorage("chunk:" + session.UploadID)
		logger.Infof("已清理过期上传会话 upload_id=%s", session.UploadID)
	}
}

func (a *App) cleanupPresignSessionWithOwnership(st storage.Storage, session *repo.PresignSession) {
	claimed, err := a.claimPresignForCleanup(session.UploadID, session.Mode)
	if err != nil {
		logger.Errorf("清理预签名会话：接管失败 upload_id=%s: %v", session.UploadID, err)
		return
	}
	if !claimed {
		// A live confirm/upload/cancel/cleanup owns this session, or another
		// pass already moved it; leave it alone.
		return
	}
	defer a.untrackPresignClaim(session.UploadID)
	a.cleanupClaimedPresignSession(st, session)
}

func (a *App) taskCleanExpiredPresign(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("清理过期预签名会话异常: %v", r)
		}
	}()
	_ = a.RefreshSettings(ctx, false)
	st, err := a.Storage()
	if err != nil {
		logger.Errorf("清理过期预签名会话：初始化存储失败: %v", err)
		return
	}
	sessions, err := a.Store.ListExpiredPresignSessions(repo.Now())
	if err != nil {
		logger.Errorf("清理过期预签名会话：查询失败: %v", err)
		return
	}
	for _, session := range sessions {
		a.cleanupPresignSessionWithOwnership(st, session)
	}
}

func (a *App) taskCleanAccountData(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("清理账户数据异常: %v", r)
		}
	}()
	_ = a.RefreshSettings(ctx, false)
	now := repo.Now()
	days := a.Cfg.Int("log_retention_days")
	if days < 1 {
		days = 30
	}
	_ = a.Store.DeleteLogsBefore(now.AddDate(0, 0, -days))
	_ = a.Store.DeleteExpiredEmailCodes(now)
	_ = a.Store.DeleteExpiredOAuthStates(now)
	_ = a.Store.DeleteExpiredAuthTickets(now)
	_ = a.Store.DeleteDailyUsageBefore(now.AddDate(0, 0, -400))
}
