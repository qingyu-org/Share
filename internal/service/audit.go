package service

import (
	"strings"

	"github.com/qingyu-org/Share/internal/repo"
)

type LogInput struct {
	Actor     *Actor
	FileCode  string
	FileID    *int64
	FileName  string
	FileSize  int64
	FileType  string
	Status    string
	Detail    string
	IP        string
	Region    string
	UserAgent string
}

func (a *App) WriteLog(kind string, in LogInput) {
	status := in.Status
	if status == "" {
		status = "ok"
	}
	var uid *int64
	username := ""
	ip := in.IP
	region := in.Region
	if in.Actor != nil {
		if !in.Actor.IsGuest {
			uid = in.Actor.EffectiveUserID()
			username = in.Actor.Username
		}
		if ip == "" {
			ip = in.Actor.IP
		}
		if region == "" {
			region = in.Actor.Region
		}
	}
	trunc := func(s string, n int) *string {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		runes := []rune(s)
		if len(runes) > n {
			s = string(runes[:n])
		}
		return &s
	}
	l := &repo.AccessLog{
		Kind:      kind,
		UserID:    uid,
		Username:  trunc(username, 64),
		FileCode:  trunc(in.FileCode, 255),
		FileID:    in.FileID,
		FileName:  trunc(in.FileName, 255),
		FileSize:  in.FileSize,
		FileType:  trunc(in.FileType, 32),
		IP:        trunc(ip, 64),
		Region:    trunc(region, 255),
		UserAgent: trunc(in.UserAgent, 255),
		Status:    status,
		Detail:    trunc(in.Detail, 1000),
		CreatedAt: repo.Now(),
	}
	if l.FileSize < 0 {
		l.FileSize = 0
	}
	if err := a.Store.InsertLog(l); err != nil {
		// Audit logging is best-effort and must never fail the business path.
		return
	}
}

// logFileIDForCode resolves the immutable file row ID at log-write time so a
// later reuse of the same share code cannot make old records point at a
// different file.
func (a *App) logFileIDForCode(code string) *int64 {
	if strings.TrimSpace(code) == "" {
		return nil
	}
	fc, err := a.Store.GetFileByCode(code)
	if err != nil || fc == nil {
		return nil
	}
	id := fc.ID
	return &id
}

func (a *App) RecordUpload(actor *Actor, fileCode, fileName string, size int64, fileType string, res *QuotaReservation, ip, region, ua string) {
	a.WriteLog("upload", LogInput{Actor: actor, FileCode: fileCode, FileID: a.logFileIDForCode(fileCode), FileName: fileName, FileSize: size, FileType: fileType, IP: ip, Region: region, UserAgent: ua})
	if actor == nil || actor.IsGuest {
		return
	}
	uid := actor.EffectiveUserID()
	if uid == nil {
		return
	}
	if res == nil {
		_ = a.Store.BumpUsage(*uid, size, 0, 1, 0)
	}
	if *uid > 0 {
		_ = a.Store.BumpUserTotals(*uid, size, 0, 1, 0)
	} else {
		_ = a.Store.BumpUsageTotals(*uid, size, 0, 1, 0)
	}
}

func (a *App) RecordDownload(actor *Actor, fileCode, fileName string, size int64, fileType, status string, res *QuotaReservation, ip, region, ua string) {
	a.WriteLog("download", LogInput{Actor: actor, FileCode: fileCode, FileID: a.logFileIDForCode(fileCode), FileName: fileName, FileSize: size, FileType: fileType, Status: status, IP: ip, Region: region, UserAgent: ua})
	if actor == nil || actor.IsGuest {
		return
	}
	uid := actor.EffectiveUserID()
	if uid == nil || res != nil {
		return
	}
	_ = a.Store.BumpUsage(*uid, 0, size, 0, 1)
	if *uid > 0 {
		_ = a.Store.BumpUserTotals(*uid, 0, size, 0, 1)
	} else {
		_ = a.Store.BumpUsageTotals(*uid, 0, size, 0, 1)
	}
}
