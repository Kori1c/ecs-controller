package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/Kori1c/ecs-controller/internal/backup"
)

func (s *Server) createBackup(w http.ResponseWriter, r *http.Request, data map[string]any) {
	password := stringValue(data["password"])
	if err := backup.ValidatePassword(password); err != nil {
		s.error(w, http.StatusBadRequest, err.Error())
		return
	}

	s.backupMu.Lock()
	defer s.backupMu.Unlock()

	encrypted, filename, err := backup.CreateEncrypted(s.Store, s.DataDir, password)
	if err != nil {
		s.error(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Content-Length", fmt.Sprint(len(encrypted)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encrypted)
}

func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, backup.BackupUploadMaxBytes)
	if err := r.ParseMultipartForm(backup.BackupUploadMaxBytes); err != nil {
		s.error(w, http.StatusBadRequest, "备份文件过大或格式无效")
		return
	}
	password := r.FormValue("password")
	if err := backup.ValidatePassword(password); err != nil {
		s.error(w, http.StatusBadRequest, err.Error())
		return
	}
	file, _, err := r.FormFile("backup")
	if err != nil {
		s.error(w, http.StatusBadRequest, "请选择有效的备份文件")
		return
	}
	defer file.Close()
	encrypted, err := io.ReadAll(io.LimitReader(file, backup.BackupUploadMaxBytes+1))
	if err != nil || len(encrypted) > backup.BackupUploadMaxBytes {
		s.error(w, http.StatusBadRequest, "备份文件过大")
		return
	}

	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	tmpDir, err := os.MkdirTemp(s.DataDir, ".ecs-restore-*")
	if err != nil {
		s.error(w, http.StatusInternalServerError, "无法创建恢复临时目录")
		return
	}
	defer os.RemoveAll(tmpDir)
	restored, err := backup.ExtractEncrypted(encrypted, password, tmpDir)
	if err != nil {
		s.error(w, http.StatusBadRequest, "备份校验失败: "+err.Error())
		return
	}
	if err := s.Store.RestoreSnapshot(restored.SnapshotPath, restored.EncryptionKey); err != nil {
		s.error(w, http.StatusInternalServerError, "恢复数据库失败: "+err.Error())
		return
	}
	logoErr := backup.ReplaceBrandLogos(s.DataDir, restored.Logos)
	// The database is already restored at this point. Keep the result usable if
	// an optional custom Logo cannot be written, while recording the detail.
	message := "备份已恢复，请使用备份中的管理员凭据重新登录"
	if logoErr != nil {
		s.Store.AddLog("warning", "备份已恢复，但 Logo 文件恢复失败: "+logoErr.Error())
		message += "；Logo 恢复失败"
	}
	http.SetCookie(w, &http.Cookie{Name: "ecs_session", MaxAge: -1, Path: "/"})
	s.json(w, http.StatusOK, map[string]any{"success": true, "message": message})
}

func (s *Server) runRemoteBackup(w http.ResponseWriter) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()

	filename, remoteKey, err := backup.ExecuteRemoteBackup(rctx(), s.Store, s.DataDir)
	now := time.Now().Unix()
	_ = s.Store.SetSetting("remote_backup_last_at", strconv.FormatInt(now, 10))
	if err != nil {
		_ = s.Store.SetSetting("remote_backup_last_status", "error")
		_ = s.Store.SetSetting("remote_backup_last_error", err.Error())
		s.Store.AddLog("warning", "手动远程备份失败: "+err.Error())
		s.error(w, 400, "远程备份失败: "+err.Error())
		return
	}
	_ = s.Store.SetSetting("remote_backup_last_status", "ok")
	_ = s.Store.SetSetting("remote_backup_last_error", "")
	s.Store.AddLog("info", fmt.Sprintf("手动远程备份成功: %s (%s)", filename, remoteKey))
	s.json(w, 200, map[string]any{
		"success":   true,
		"message":   "远程备份已完成",
		"filename":  filename,
		"remoteKey": remoteKey,
		"lastAt":    now,
	})
}
