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
	"strings"
	"time"

	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/response"
)

const ChunkSizeInMB = 16
const MaxStmtSize = 1000000

const (
	BackupTypeBackup  = "backup"
	BackupTypeRestore = "restore"
)

type BackupStatus struct {
	w        *Website
	Finished bool   `json:"finished"` // true | false
	Type     string `json:"type"`     // type = backup|restore
	Percent  int    `json:"percent"`  // 0-100
	Message  string `json:"message"`  // current message
}

var backupStatus *BackupStatus

func (w *Website) GetBackupStatus() *BackupStatus {
	return backupStatus
}

func (w *Website) NewBackup() (*BackupStatus, error) {
	if backupStatus != nil && backupStatus.Finished == false {
		return nil, errors.New(w.Tr("TaskIsRunningPleaseWait"))
	}

	backupStatus = &BackupStatus{
		w:        w,
		Finished: false,
		Percent:  0,
		Message:  "",
	}

	return backupStatus, nil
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
				bs.Percent = int(curSize * 100 / size)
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
	bs.Type = BackupTypeBackup
	bs.Percent = 0
	defer func() {
		bs.Finished = true
		time.AfterFunc(3*time.Second, func() {
			if bs.Finished {
				backupStatus = nil
			}
		})
	}()
	// 备份格式为 .zip：manifest.json + 每表 NDJSON 数据文件 + template/ + static/
	backupFile := bs.w.DataPath + "backup/" + time.Now().Format("20060102150405.zip")
	// create dir
	_ = os.MkdirAll(bs.w.DataPath+"backup/", os.ModePerm)
	outFile, err := os.Create(backupFile)
	if err != nil {
		return err
	}
	completed := false
	defer func() {
		if !completed {
			_ = os.Remove(backupFile)
		}
	}()
	zipWriter := zip.NewWriter(outFile)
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
	bs.Message = bs.w.Tr("BackingUpTemplate")
	tplDir := bs.w.GetTemplateDir()
	if tplDir != "" {
		zipDirToZip(zipWriter, tplDir, "template/")

		// 备份模板静态文件 public/static/{模板名称}
		bs.Message = bs.w.Tr("BackingUpStaticFiles")
		staticDir := filepath.Join(bs.w.PublicPath, "static", filepath.Base(tplDir))
		zipDirToZip(zipWriter, staticDir, "static/")
	}

	log.Printf("dumping.all.done.cost[%s], elapsed", time.Since(t).String())

	// 先显式关闭 zip 与文件再标记完成，避免留下半截备份包。
	if err := zipWriter.Close(); err != nil {
		return err
	}
	if err := outFile.Close(); err != nil {
		return err
	}
	completed = true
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
	bs.Type = BackupTypeRestore
	bs.Percent = 0
	defer func() {
		bs.Finished = true
		time.AfterFunc(3*time.Second, func() {
			if bs.Finished {
				backupStatus = nil
			}
		})
	}()
	backupFile, err := bs.w.sanitizeBackupPath(fileName)
	if err != nil {
		bs.Message = err.Error()
		return err
	}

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
		bs.Message = err.Error()
		return err
	}
	defer outFile.Close()

	engine, err := detectLegacySQLEngine(outFile)
	if err != nil {
		bs.Message = err.Error()
		return err
	}
	if err := bs.checkLegacyEngineMatch(engine); err != nil {
		return err
	}
	if _, err := outFile.Seek(0, io.SeekStart); err != nil {
		bs.Message = err.Error()
		return err
	}

	var size int64 = 0
	if stat, statErr := outFile.Stat(); statErr == nil {
		size = stat.Size()
	}
	if err := bs.dumper().RestoreSQL(outFile, size); err != nil {
		bs.Message = err.Error()
		return err
	}
	return nil
}

// restoreFromZip 兼容旧版 database.sql 备份包，并优先识别新版的 manifest.json。
func (bs *BackupStatus) restoreFromZip(backupFile string) error {
	zipReader, err := zip.OpenReader(backupFile)
	if err != nil {
		bs.Message = err.Error()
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
		bs.Message = err.Error()
		return err
	}
	if findZipEntry(zipReader.File, "database.sql") == nil {
		err := errors.New("backup database.sql not found")
		bs.Message = err.Error()
		return err
	}
	if err := bs.checkLegacyEngineMatch(engine); err != nil {
		return err
	}
	if err := bs.restoreTemplateAndStaticFromZip(zipReader); err != nil {
		bs.Message = err.Error()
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
			bs.Message = restoreErr.Error()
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
		bs.Message = err.Error()
		return err
	}
	return nil
}

func (w *Website) GetBackupList() []response.BackupInfo {
	files, _ := os.ReadDir(w.DataPath + "backup/")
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
		fileList = append(fileList, response.BackupInfo{
			Name:    file.Name(),
			LastMod: info.ModTime().Unix(),
			Size:    info.Size(),
			Remark:  w.GetBackupRemark(file.Name()),
		})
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

	_, err = os.Stat(backupFile)
	if err != nil {
		return err
	}

	err = os.Remove(backupFile)
	if err != nil {
		return err
	}
	// 同步删除备注 sidecar 文件
	_ = os.Remove(backupFile + ".remark.json")

	return nil
}

// GetBackupRemark 读取备份文件对应的备注（sidecar JSON 文件）。
// 文件不存在或解析失败时返回空字符串。
func (w *Website) GetBackupRemark(fileName string) string {
	backupFile, err := w.sanitizeBackupPath(fileName)
	if err != nil {
		return ""
	}
	buf, err := os.ReadFile(backupFile + ".remark.json")
	if err != nil {
		return ""
	}
	var data map[string]string
	if err := json.Unmarshal(buf, &data); err != nil {
		return ""
	}
	return data["remark"]
}

// SetBackupRemark 为备份文件写入备注（sidecar JSON 文件）。
func (w *Website) SetBackupRemark(fileName, remark string) error {
	backupFile, err := w.sanitizeBackupPath(fileName)
	if err != nil {
		return err
	}
	_, err = os.Stat(backupFile)
	if err != nil {
		return err
	}
	data := map[string]string{"remark": remark}
	buf, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return os.WriteFile(backupFile+".remark.json", buf, os.ModePerm)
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
