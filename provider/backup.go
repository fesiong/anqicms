package provider

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/response"
)

const ChunkSizeInMB = 16
const MaxStmtSize = 1000000

const (
	BackupTypeBackup  = "backup"
	BackupTypeRestore = "restore"

	BackupTriggerManual   = "manual"
	BackupTriggerSchedule = "schedule"
)

type BackupStatus struct {
	w            *Website
	spaceCounter *countedWriter // 写盘字节计数，用于运行时磁盘空间闸门
	Finished     bool           `json:"finished"` // true | false
	Type         string         `json:"type"`     // type = backup|restore
	Trigger      string         `json:"trigger"`  // trigger = manual|schedule
	Percent      int            `json:"percent"`  // 0-100
	Message      string         `json:"message"`  // current message
}

// 备份/恢复状态按站点隔离：定时备份与手动备份、多站点并发时不得互相覆盖。
var (
	backupStatusMu sync.Mutex
	backupStatuses sync.Map // siteId -> *BackupStatus
)

func backupSiteKey(w *Website) uint {
	if w == nil {
		return 0
	}
	return w.Id
}

// GetBackupStatus 返回当前站点的任务状态快照（只读），避免并发序列化内部可变对象。
func (w *Website) GetBackupStatus() *BackupStatus {
	backupStatusMu.Lock()
	defer backupStatusMu.Unlock()
	v, ok := backupStatuses.Load(backupSiteKey(w))
	if !ok {
		return nil
	}
	bs := v.(*BackupStatus)
	if bs == nil {
		return nil
	}
	return &BackupStatus{
		Finished: bs.Finished,
		Type:     bs.Type,
		Trigger:  bs.Trigger,
		Percent:  bs.Percent,
		Message:  bs.Message,
	}
}

// 以下 setter 统一在 backupStatusMu 下更新进度字段，与 GetBackupStatus 的快照读取互斥。
func (bs *BackupStatus) setType(taskType string) {
	backupStatusMu.Lock()
	bs.Type = taskType
	backupStatusMu.Unlock()
}

func (bs *BackupStatus) setMessage(message string) {
	backupStatusMu.Lock()
	bs.Message = message
	backupStatusMu.Unlock()
}

func (bs *BackupStatus) setPercent(percent int) {
	backupStatusMu.Lock()
	bs.Percent = percent
	backupStatusMu.Unlock()
}

func (bs *BackupStatus) advancePercent() {
	backupStatusMu.Lock()
	if bs.Percent < 99 {
		bs.Percent++
	}
	backupStatusMu.Unlock()
}

func (w *Website) NewBackup() (*BackupStatus, error) {
	return w.newBackupWithTrigger(BackupTriggerManual)
}

func (w *Website) newBackupWithTrigger(trigger string) (*BackupStatus, error) {
	backupStatusMu.Lock()
	defer backupStatusMu.Unlock()
	key := backupSiteKey(w)
	if v, ok := backupStatuses.Load(key); ok {
		if s := v.(*BackupStatus); s != nil && !s.Finished {
			return nil, errors.New(w.Tr("TaskIsRunningPleaseWait"))
		}
	}

	status := &BackupStatus{
		w:        w,
		Finished: false,
		Trigger:  trigger,
		Percent:  0,
		Message:  "",
	}
	backupStatuses.Store(key, status)
	return status, nil
}

// finish 标记任务结束，并在 3 秒宽限期后清理状态（供前端轮询看到结束态）。
func (bs *BackupStatus) finish() {
	backupStatusMu.Lock()
	bs.Finished = true
	backupStatusMu.Unlock()
	time.AfterFunc(3*time.Second, func() {
		backupStatusMu.Lock()
		defer backupStatusMu.Unlock()
		if v, ok := backupStatuses.Load(backupSiteKey(bs.w)); ok && v == bs && bs.Finished {
			backupStatuses.Delete(backupSiteKey(bs.w))
		}
	})
}

// backupDumper isolates the engine-specific parts of backup/restore (spec
// §3.7). backup.go keeps the shared container (zip with database.sql +
// template/), status/progress and backup-file management.
//
// Implementations: backup_mysql.go (pre-dual-engine SQL/zip format kept
// byte-for-byte compatible) and backup_postgres.go (pg_catalog DDL + COPY-free
// INSERT dump + PostgreSQL restore).
type backupDumper interface {
	DumpSchema(table string, writer io.Writer) error
	DumpRows(table string, writer io.Writer) error
	RestoreSQL(r io.Reader, size int64) error
	Truncate(table string) error
}

func (bs *BackupStatus) dumper() backupDumper {
	if bs.w != nil && bs.w.DB != nil && dialect.Of(bs.w.DB).Kind() == dialect.Postgres {
		return &postgresBackupDumper{bs: bs}
	}
	return &mysqlBackupDumper{bs: bs}
}

// restoreSQLStream reads a dump script statement by statement. Statements are
// delimited by a line ending in ";\n" (the format both dumpers emit: one row
// group per line, values containing newlines are escaped), which also keeps
// backward compatibility with legacy MySQL .sql backups.
//
// handle receives the full statement and its first line (used for progress
// messages and the *_logs skip rule). Read errors other than EOF abort the
// restore; handle errors abort too.
func (bs *BackupStatus) restoreSQLStream(r io.Reader, size int64, handle func(stmt, firstLine string) error) error {
	reader := bufio.NewReader(r)
	var buf strings.Builder
	var curSize int64
	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		isEOF := err == io.EOF
		buf.WriteString(line)
		if strings.HasSuffix(line, ";\n") || isEOF {
			stmt := buf.String()
			buf.Reset()
			if size > 0 {
				curSize += int64(len(stmt))
				bs.setPercent(int(curSize * 100 / size))
			}
			if strings.TrimSpace(stmt) == "" {
				if isEOF {
					return nil
				}
				continue
			}
			firstLine := stmt
			if lnIndex := strings.IndexByte(stmt, '\n'); lnIndex > 0 {
				firstLine = stmt[:lnIndex]
			}
			if herr := handle(stmt, firstLine); herr != nil {
				return herr
			}
		}
		if isEOF {
			return nil
		}
	}
}

func (bs *BackupStatus) BackupData() error {
	bs.setType(BackupTypeBackup)
	bs.setPercent(0)
	defer bs.finish()
	// 执行前磁盘空间闸门：不足则直接拒绝，不创建任何备份文件。
	if _, _, ok, msg := CheckBackupSpace(bs.w); !ok {
		bs.setMessage(msg)
		return errors.New(msg)
	}
	// 备份格式为 .zip：manifest.json + 每表 NDJSON 数据文件 + template/ + static/
	dir, err := ensureBackupDir(bs.w)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	backupFile := filepath.Join(dir, time.Now().Format("20060102150405")+".zip")
	outFile, err := os.Create(backupFile)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	completed := false
	defer func() {
		if !completed {
			_ = os.Remove(backupFile)
		}
	}()
	counter := &countedWriter{w: outFile}
	bs.spaceCounter = counter
	zipWriter := zip.NewWriter(counter)
	defer func() {
		_ = zipWriter.Close()
		_ = outFile.Close()
	}()

	t := time.Now()

	tables, err := bs.w.DB.Migrator().GetTables()
	if err != nil {
		return err
	}
	sort.Strings(tables)

	// 新格式：manifest.json + 每表一个流式 NDJSON，跨引擎恢复按目标库
	// 当前表结构写回；旧版 database.sql 仍由 restoreFromSQL 兼容。
	if err := bs.writeV2BackupData(zipWriter, tables); err != nil {
		return err
	}

	// 备份当前模板目录
	bs.setMessage(bs.w.Tr("BackingUpTemplate"))
	tplDir := bs.w.GetTemplateDir()
	if tplDir != "" {
		zipDirToZip(zipWriter, tplDir, "template/")

		// 备份模板静态文件 public/static/{模板名称}
		bs.setMessage(bs.w.Tr("BackingUpStaticFiles"))
		staticDir := filepath.Join(bs.w.PublicPath, "static", filepath.Base(tplDir))
		zipDirToZip(zipWriter, staticDir, "static/")
	}

	log.Printf("dumping.all.done.cost[%s], elapsed", time.Since(t).String())

	// 先显式关闭 zip 与文件再标记完成，避免留下半截备份包。
	if err := zipWriter.Close(); err != nil {
		bs.setMessage(err.Error())
		return err
	}
	if err := outFile.Close(); err != nil {
		bs.setMessage(err.Error())
		return err
	}
	completed = true

	backupName := filepath.Base(backupFile)
	if bs.Trigger == BackupTriggerSchedule {
		cfg := bs.w.GetBackupSchedule()
		remark := cfg.RemarkPrefix
		if remark == "" {
			remark = "自动备份"
		}
		_ = bs.w.SetBackupMeta(backupName, "trigger", BackupTriggerSchedule)
		_ = bs.w.SetBackupMeta(backupName, "remark", remark+" "+time.Now().Format("2006-01-02 15:04"))
	}
	// 用实际落盘字节数更新空间预估基线；不能在 Close 后调用 outFile.Stat()（必返回 file already closed）。
	if counter.written > 0 {
		if err := UpdateBackupSchedule(bs.w, func(cfg *config.PluginBackupScheduleConfig) (bool, error) {
			cfg.LastBackupSize = counter.written
			return true, nil
		}); err != nil {
			log.Printf("站点 %d 更新备份大小基线失败：%v", bs.w.Id, err)
		}
	}

	// 备份专用远端存储：本地 zip 完整落盘后流式上传，失败保留本地副本并报错。
	ossCfg := bs.w.GetBackupOss()
	if ossCfg.Configured() {
		bs.setMessage(bs.w.Tr("UploadingBackupToOss"))
		if _, err := bs.w.uploadBackupToOss(backupName); err != nil {
			bs.setMessage(err.Error())
			return err
		}
		if !ossCfg.KeepLocal {
			_ = os.Remove(backupFile)
		}
	}
	return nil
}

// zipDirToZip 将 srcDir 目录下的所有文件写入 zipWriter，zip 内部路径前缀为 zipPrefix（如 "template/"）
func zipDirToZip(zipWriter *zip.Writer, srcDir, zipPrefix string) {
	if srcDir == "" {
		return
	}
	if _, err := os.Stat(srcDir); err != nil {
		return
	}
	_ = filepath.Walk(srcDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		// 计算相对 zip 内部的路径：<zipPrefix><相对srcDir的路径>
		relPath, err := filepath.Rel(srcDir, path)
		if err != nil {
			return nil
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return nil
		}
		header.Name = zipPrefix + filepath.ToSlash(relPath)
		header.Method = zip.Deflate
		writer, err := zipWriter.CreateHeader(header)
		if err != nil {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		_, _ = io.Copy(writer, f)
		return nil
	})
}

func (bs *BackupStatus) RestoreData(fileName string) error {
	bs.setType(BackupTypeRestore)
	bs.setPercent(0)
	defer bs.finish()
	backupFile, downloaded, err := bs.w.EnsureLocalBackupFile(fileName)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	defer func() {
		if downloaded && !bs.w.GetBackupOss().KeepLocal {
			_ = os.Remove(backupFile)
		}
	}()

	// 兼容两种格式：旧的 .sql 文件与 .zip 包（新包为 manifest.json + NDJSON，旧包为 database.sql）
	if strings.HasSuffix(fileName, ".zip") {
		return bs.restoreFromZip(backupFile)
	}
	return bs.restoreFromSQL(backupFile)
}

// restoreFromSQL 处理旧的纯 SQL 备份文件
func (bs *BackupStatus) restoreFromSQL(backupFile string) error {
	outFile, err := os.Open(backupFile)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	defer outFile.Close()

	engine, err := detectLegacySQLEngine(outFile)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	if err := bs.checkLegacyEngineMatch(engine); err != nil {
		return err
	}
	if _, err := outFile.Seek(0, io.SeekStart); err != nil {
		bs.setMessage(err.Error())
		return err
	}

	var size int64 = 0
	if stat, statErr := outFile.Stat(); statErr == nil {
		size = stat.Size()
	}
	if err := bs.dumper().RestoreSQL(outFile, size); err != nil {
		bs.setMessage(err.Error())
		return err
	}
	return nil
}

// restoreFromZip 兼容旧版 database.sql 备份包，并优先识别新版的 manifest.json。
func (bs *BackupStatus) restoreFromZip(backupFile string) error {
	zipReader, err := zip.OpenReader(backupFile)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	defer zipReader.Close()

	// 新格式：manifest.json + 流式 data/*.ndjson，可双向恢复。
	if findZipEntry(zipReader.File, backupManifestEntry) != nil {
		return bs.restoreV2Zip(zipReader)
	}

	// 旧格式：database.sql，只能在相同数据库引擎上恢复。
	engine, err := legacyZipEngine(zipReader)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	if findZipEntry(zipReader.File, "database.sql") == nil {
		err := errors.New("backup database.sql not found")
		bs.setMessage(err.Error())
		return err
	}
	if err := bs.checkLegacyEngineMatch(engine); err != nil {
		return err
	}
	if err := bs.restoreTemplateAndStaticFromZip(zipReader); err != nil {
		bs.setMessage(err.Error())
		return err
	}

	// 再还原数据库（SQL 解析/执行按当前方言走 dumper）
	for _, f := range zipReader.File {
		if f.Name != "database.sql" {
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			return openErr
		}
		restoreErr := bs.dumper().RestoreSQL(rc, int64(f.UncompressedSize64))
		_ = rc.Close()
		if restoreErr != nil {
			bs.setMessage(restoreErr.Error())
			return restoreErr
		}
	}

	return nil
}

func (bs *BackupStatus) restoreTemplateAndStaticFromZip(zipReader *zip.ReadCloser) error {
	// 先还原模板文件
	tplDir := bs.w.GetTemplateDir()
	if tplDir != "" {
		cleanTplDir := filepath.Clean(tplDir)
		for _, f := range zipReader.File {
			if !strings.HasPrefix(f.Name, "template/") {
				continue
			}
			// 计算还原到磁盘的目标路径
			relPath := strings.TrimPrefix(f.Name, "template/")
			// 跳过目录条目
			if strings.HasSuffix(f.Name, "/") {
				continue
			}
			targetPath := filepath.Join(tplDir, relPath)
			if !strings.HasPrefix(filepath.Clean(targetPath), cleanTplDir+string(filepath.Separator)) {
				continue
			}
			// 创建父目录
			if mkErr := os.MkdirAll(filepath.Dir(targetPath), os.ModePerm); mkErr != nil {
				log.Println(mkErr)
				continue
			}
			rc, openErr := f.Open()
			if openErr != nil {
				log.Println(openErr)
				continue
			}
			out, createErr := os.Create(targetPath)
			if createErr != nil {
				log.Println(createErr)
				rc.Close()
				continue
			}
			_, _ = io.Copy(out, rc)
			_ = out.Close()
			_ = rc.Close()
		}
	}

	// 还原模板静态文件 public/static/{模板名称}
	if tplDir == "" {
		return nil
	}
	staticDir := filepath.Join(bs.w.PublicPath, "static", filepath.Base(tplDir))
	cleanStaticDir := filepath.Clean(staticDir)
	for _, f := range zipReader.File {
		if !strings.HasPrefix(f.Name, "static/") {
			continue
		}
		// 计算还原到磁盘的目标路径
		relPath := strings.TrimPrefix(f.Name, "static/")
		// 跳过目录条目
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		targetPath := filepath.Join(staticDir, relPath)
		// 防止路径穿越，确保目标路径在 staticDir 内
		if !strings.HasPrefix(filepath.Clean(targetPath), cleanStaticDir+string(filepath.Separator)) {
			continue
		}
		// 创建父目录
		if mkErr := os.MkdirAll(filepath.Dir(targetPath), os.ModePerm); mkErr != nil {
			log.Println(mkErr)
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			log.Println(openErr)
			continue
		}
		out, createErr := os.Create(targetPath)
		if createErr != nil {
			log.Println(createErr)
			rc.Close()
			continue
		}
		_, _ = io.Copy(out, rc)
		_ = out.Close()
		_ = rc.Close()
	}
	return nil
}

func legacyZipEngine(zr *zip.ReadCloser) (dialect.Kind, error) {
	f := findZipEntry(zr.File, "database.sql")
	if f == nil {
		return "", nil
	}
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	return detectLegacySQLEngine(rc)
}

func (bs *BackupStatus) checkLegacyEngineMatch(source dialect.Kind) error {
	if source == "" {
		return nil
	}
	target := dialect.Of(bs.w.DB).Kind()
	if source != target {
		err := fmt.Errorf("legacy backup was created for %s and can only be restored on %s; cross-engine restore requires a new-format backup", source, target)
		bs.setMessage(err.Error())
		return err
	}
	return nil
}

func (w *Website) GetBackupList() []response.BackupInfo {
	files, _ := os.ReadDir(w.DataPath + "backup/")
	localNames := map[string]bool{}
	var fileList []response.BackupInfo
	for _, file := range files {
		// 兼容旧的 .sql 备份和新的 .zip 备份
		if !strings.HasSuffix(file.Name(), ".sql") && !strings.HasSuffix(file.Name(), ".zip") {
			continue
		}

		info, err := file.Info()
		if err != nil {
			continue
		}
		name := file.Name()
		localNames[name] = true
		location := "local"
		size, lastMod := info.Size(), info.ModTime().Unix()
		if meta := w.getBackupMeta(name); meta != nil && meta["oss_key"] != "" {
			location = "both"
			if v, err := strconv.ParseInt(meta["oss_size"], 10, 64); err == nil && v > 0 {
				size = v
			}
			if v, err := strconv.ParseInt(meta["oss_uploaded_at"], 10, 64); err == nil && v > 0 {
				lastMod = v
			}
		}
		fileList = append(fileList, response.BackupInfo{
			Name:     name,
			LastMod:  lastMod,
			Size:     size,
			Remark:   w.GetBackupRemark(name),
			Trigger:  w.GetBackupTrigger(name),
			Location: location,
		})
	}
	// 仅远端存储（keep_local=false 已删除本地副本）：由 sidecar 还原列表项
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".remark.json") {
			continue
		}
		name := strings.TrimSuffix(file.Name(), ".remark.json")
		if localNames[name] {
			continue
		}
		meta := w.getBackupMeta(name)
		if meta == nil || meta["oss_key"] == "" {
			continue
		}
		size, _ := strconv.ParseInt(meta["oss_size"], 10, 64)
		lastMod, _ := strconv.ParseInt(meta["oss_uploaded_at"], 10, 64)
		if lastMod == 0 {
			if info, err := file.Info(); err == nil {
				lastMod = info.ModTime().Unix()
			}
		}
		fileList = append(fileList, response.BackupInfo{
			Name:     name,
			LastMod:  lastMod,
			Size:     size,
			Remark:   meta["remark"],
			Trigger:  meta["trigger"],
			Location: "oss",
		})
	}
	// 远端对象存在但本地 sidecar 丢失：以远端列表兜底，保证仍可恢复/下载/删除
	if remote, err := w.listBackupOssObjects(); err == nil {
		known := make(map[string]bool, len(fileList))
		for _, item := range fileList {
			known[item.Name] = true
		}
		for name, obj := range remote {
			if known[name] {
				continue
			}
			fileList = append(fileList, response.BackupInfo{
				Name:     name,
				LastMod:  obj.ModTime.Unix(),
				Size:     obj.Size,
				Location: "oss",
			})
		}
	}
	sort.Slice(fileList, func(i, j int) bool {
		first, second := fileList[i], fileList[j]
		return first.LastMod > second.LastMod
	})

	return fileList
}

func (w *Website) sanitizeBackupPath(fileName string) (string, error) {
	if fileName == "" {
		return "", errors.New(w.Tr("BackupFileDoesNotExist"))
	}
	backupDir := filepath.Clean(w.DataPath+"backup/") + string(filepath.Separator)
	cleanPath := filepath.Clean(w.DataPath + "backup/" + fileName)
	if !strings.HasPrefix(cleanPath, backupDir) {
		return "", errors.New(w.Tr("InvalidFilePath"))
	}
	return cleanPath, nil
}

func (w *Website) DeleteBackupData(fileName string) error {
	backupFile, err := w.sanitizeBackupPath(fileName)
	if err != nil {
		return err
	}
	sidecar := backupFile + ".remark.json"
	_, localErr := os.Stat(backupFile)
	_, sidecarErr := os.Stat(sidecar)
	ossEnabled := w.GetBackupOss().Configured()
	if localErr != nil && sidecarErr != nil && !ossEnabled {
		return localErr
	}

	// 先删远端对象，成功后再删本地与 sidecar，避免产生无人管理的远端孤儿备份。
	if ossEnabled {
		key := w.backupOssKeyForFile(fileName)
		exists, exErr := w.backupOssExists(key)
		if exErr != nil {
			return fmt.Errorf("检查远端备份失败：%w", exErr)
		}
		if exists {
			if err := w.deleteBackupFromOss(key); err != nil {
				return fmt.Errorf("删除远端备份失败：%w", err)
			}
		}
	}
	if localErr == nil {
		if err := os.Remove(backupFile); err != nil {
			return err
		}
	}
	// 同步删除备注 sidecar 文件
	_ = os.Remove(sidecar)

	return nil
}

func (w *Website) getBackupMeta(fileName string) map[string]string {
	backupFile, err := w.sanitizeBackupPath(fileName)
	if err != nil {
		return nil
	}
	buf, err := os.ReadFile(backupFile + ".remark.json")
	if err != nil {
		return nil
	}
	var data map[string]string
	if err := json.Unmarshal(buf, &data); err != nil {
		return nil
	}
	return data
}

// SetBackupMeta 写入备份 sidecar 的单个元信息键，保留已有键（remark / trigger）。
func (w *Website) SetBackupMeta(fileName, key, value string) error {
	backupFile, err := w.sanitizeBackupPath(fileName)
	if err != nil {
		return err
	}
	// 仅远端备份（本地 zip 已删除）仍保留 sidecar 作为元信息载体，允许改写备注。
	if _, localErr := os.Stat(backupFile); localErr != nil {
		if _, metaErr := os.Stat(backupFile + ".remark.json"); metaErr != nil {
			return localErr
		}
	}
	data := w.getBackupMeta(fileName)
	if data == nil {
		data = map[string]string{}
	}
	data[key] = value
	buf, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return os.WriteFile(backupFile+".remark.json", buf, os.ModePerm)
}

// GetBackupRemark 读取备份文件对应的备注（sidecar JSON 文件）。
func (w *Website) GetBackupRemark(fileName string) string {
	return w.getBackupMeta(fileName)["remark"]
}

// GetBackupTrigger 读取备份来源：schedule=定时生成，空值/其它=手动或旧备份。
func (w *Website) GetBackupTrigger(fileName string) string {
	return w.getBackupMeta(fileName)["trigger"]
}

// SetBackupRemark 为备份文件写入备注，同时保留 trigger 等既有元信息。
func (w *Website) SetBackupRemark(fileName, remark string) error {
	return w.SetBackupMeta(fileName, "remark", remark)
}

func (w *Website) ImportBackupFile(file io.Reader, fileName string) error {
	backupFile, err := w.sanitizeBackupPath(fileName)
	if err != nil {
		return err
	}
	// create dir
	_ = os.MkdirAll(w.DataPath+"backup/", os.ModePerm)

	outFile, err := os.Create(backupFile)
	if err != nil {
		return err
	}
	defer outFile.Close()

	l, err := io.Copy(outFile, file)
	log.Println("copydata", l, err)

	return err
}

func (w *Website) GetBackupFilePath(fileName string) (string, error) {
	return w.sanitizeBackupPath(fileName)
}

func (w *Website) CleanupWebsiteData(cleanUploads bool) {
	t := time.Now()

	tables, err := w.DB.Migrator().GetTables()
	if err != nil {
		return
	}

	dumper := (&BackupStatus{w: w}).dumper()
	for _, table := range tables {
		// 排除几个表
		if table == "admin_groups" ||
			table == "admin_login_logs" ||
			table == "admin_logs" ||
			table == "admins" ||
			table == "settings" ||
			table == "websites" {
			continue
		}
		if err = dumper.Truncate(table); err != nil {
			log.Println(err)
			continue
		}
	}
	if cleanUploads {
		_ = os.RemoveAll(w.PublicPath + "uploads/")
	}
	// 清理cache
	w.DeleteCache()
	w.RemoveHtmlCache()
	// 重新初始化
	w.InitModelData()

	log.Printf("清空整站数据.用时[%s]", time.Since(t).String())
}
