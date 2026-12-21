package provider

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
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
	// 备份格式为 .zip，其中包含 database.sql 和 template/ 目录
	backupFile := bs.w.DataPath + "backup/" + time.Now().Format("20060102150405.zip")
	// create dir
	_ = os.MkdirAll(bs.w.DataPath+"backup/", os.ModePerm)
	outFile, err := os.Create(backupFile)
	if err != nil {
		return err
	}
	defer outFile.Close()
	zipWriter := zip.NewWriter(outFile)
	defer zipWriter.Close()

	t := time.Now()

	tables, err := bs.w.DB.Migrator().GetTables()
	if err != nil {
		return err
	}

	// 先把所有表结构/数据写入一个内存中的 sql 文件
	sqlWriter, err := zipWriter.Create("database.sql")
	if err != nil {
		return err
	}
	dumper := bs.dumper()
	for _, table := range tables {
		if bs.Percent < 99 {
			bs.Percent++
		}
		bs.Message = bs.w.Tr("BackingUp%s", table)
		// 跳过logs表
		if strings.Contains(table, "_logs") {
			continue
		}
		// 表结构与数据都按当前方言写入 sqlWriter
		if err = dumper.DumpSchema(table, sqlWriter); err != nil {
			log.Println(err)
			continue
		}
		if err = dumper.DumpRows(table, sqlWriter); err != nil {
			log.Println(err)
			continue
		}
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

	// 兼容两种格式：旧的 .sql 文件 和新的 .zip 包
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

// restoreFromZip 处理新的 .zip 备份包，包内含 database.sql 和 template/ 目录
func (bs *BackupStatus) restoreFromZip(backupFile string) error {
	zipReader, err := zip.OpenReader(backupFile)
	if err != nil {
		bs.Message = err.Error()
		return err
	}
	defer zipReader.Close()

	// 先还原模板文件
	tplDir := bs.w.GetTemplateDir()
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

	// 还原模板静态文件 public/static/{模板名称}
	staticDir := filepath.Join(bs.w.PublicPath, "static", filepath.Base(tplDir))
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
		if !strings.HasPrefix(filepath.Clean(targetPath), filepath.Clean(staticDir)+string(filepath.Separator)) {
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
