package provider

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"kandaoni.com/anqicms/library/dialect"
	"mime/multipart"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

func (w *Website) GetDesignList() []response.DesignPackage {
	// 读取目录
	designPath := w.RootPath + "template"
	entries, err := os.ReadDir(designPath)
	if err != nil {
		return nil
	}

	var designLists []response.DesignPackage

	for _, v := range entries {
		// .开头的排除
		if strings.HasPrefix(v.Name(), ".") {
			continue
		}
		if v.IsDir() {
			var hasChange = false
			configFile := designPath + "/" + v.Name() + "/" + "config.json"
			var designInfo response.DesignPackage
			info, err := os.Stat(configFile)
			if err != nil {
				// 文件不存在
				// 尝试生成
				designInfo = response.DesignPackage{
					Name:        v.Name(),
					Version:     "",
					Created:     time.Now().Format("2006-01-02 15:04:05"),
					TplFiles:    nil,
					StaticFiles: nil,
				}
				hasChange = true
			} else {
				data, err := os.ReadFile(configFile)
				if err != nil {
					// 无法读取，只能跳过
					continue
				}
				err = json.Unmarshal(data, &designInfo)

				if err != nil {
					// 解析失败
					designInfo = response.DesignPackage{
						Name:        v.Name(),
						Version:     "",
						Created:     info.ModTime().Format("2006-01-02 15:04:05"),
						TplFiles:    nil,
						StaticFiles: nil,
					}
					hasChange = true
				}
			}
			if designInfo.Package != v.Name() {
				designInfo.Package = v.Name()
				hasChange = true
			}

			if hasChange {
				_ = w.writeDesignInfo(&designInfo)
			}

			if designInfo.Package == w.System.TemplateName {
				designInfo.Status = 1
			} else {
				designInfo.Status = 0
			}
			dataPath := designPath + "/" + designInfo.Package + "/data.db"
			_, err = os.Stat(dataPath)
			if err == nil {
				designInfo.PreviewData = true
			} else {
				designInfo.PreviewData = false
			}

			designLists = append(designLists, designInfo)
		}
	}

	return designLists
}

func (w *Website) SaveDesignInfo(req request.DesignInfoRequest) error {
	designList := w.GetDesignList()
	var designIndex = -1
	for i := range designList {
		if designList[i].Package == req.Package {
			designIndex = i
			break
		}
	}
	if designIndex == -1 {
		return errors.New(w.Tr("TemplateDoesNotExist"))
	}

	designInfo := designList[designIndex]

	designInfo.Name = req.Name
	designInfo.TemplateType = req.TemplateType
	//designInfo.Description = req.Description
	//designInfo.Version = req.Version
	//designInfo.Author = req.Author
	//designInfo.Homepage = req.Homepage
	//designInfo.Created = req.Created

	err := w.writeDesignInfo(&designInfo)

	return err
}

// DeleteDesignInfo 删除的模板，会被移动到 cache
func (w *Website) DeleteDesignInfo(packageName string) error {
	packageName = filepath.Base(packageName)
	if packageName == "" {
		return errors.New(w.Tr("TemplateDoesNotExist"))
	}
	if packageName == "default" {
		return errors.New(w.Tr("DefaultTemplateCannotBeDeleted"))
	}

	basePath := w.RootPath + "template/" + packageName
	if !strings.HasPrefix(basePath, w.RootPath+"template/") {
		return errors.New(w.Tr("TemplateDoesNotExist"))
	}

	cachePath := w.CachePath + ".history/" + packageName
	os.MkdirAll(cachePath, os.ModePerm)

	os.RemoveAll(cachePath + "/template")
	os.Rename(basePath, cachePath+"/template")
	// 读取静态文件
	staticPath := w.PublicPath + "static/" + packageName
	os.RemoveAll(cachePath + "/static")
	os.MkdirAll(cachePath, os.ModePerm)
	os.Rename(staticPath, cachePath+"/static")

	return nil
}

func (w *Website) GetDesignInfo(packageName string, scan bool) (*response.DesignPackage, error) {
	designList := w.GetDesignList()
	var designIndex = -1
	for i := range designList {
		if designList[i].Package == packageName {
			designIndex = i
			break
		}
	}
	if designIndex == -1 {
		return nil, errors.New(w.Tr("TemplateDoesNotExist"))
	}

	if !scan {
		return &designList[designIndex], nil
	}

	basePath := w.RootPath + "template/" + packageName
	var hasChange = false

	designInfo := designList[designIndex]
	// 尝试读取模板文件
	files := readAllFiles(basePath)
	if len(files) < len(designInfo.TplFiles) {
		hasChange = true
	}
	for i := range files {
		if strings.HasSuffix(files[i].Path, "config.json") || strings.HasSuffix(files[i].Path, "data.db") {
			continue
		}
		fullPath := strings.TrimPrefix(files[i].Path, basePath+"/")
		var exists = false
		for j := range designInfo.TplFiles {
			if designInfo.TplFiles[j].Path == fullPath {
				designInfo.TplFiles[j].Size = files[i].Size
				designInfo.TplFiles[j].LastMod = files[i].LastMod
				exists = true
				// 已存在，跳过
				break
			}
		}
		if !exists {
			designInfo.TplFiles = append(designInfo.TplFiles, response.DesignFile{
				Path:    fullPath,
				Remark:  "",
				Size:    files[i].Size,
				LastMod: files[i].LastMod,
			})
			hasChange = true
		}
	}
	// 读取静态文件
	staticPath := w.PublicPath + "static/" + packageName
	files = readAllFiles(staticPath)
	if len(files) < len(designInfo.StaticFiles) {
		hasChange = true
	}
	for i := range files {
		fullPath := strings.TrimPrefix(files[i].Path, staticPath+"/")
		var exists = false
		for j := range designInfo.StaticFiles {
			if designInfo.StaticFiles[j].Path == fullPath {
				designInfo.StaticFiles[j].Size = files[i].Size
				designInfo.StaticFiles[j].LastMod = files[i].LastMod
				exists = true
				// 已存在，跳过
				break
			}
		}
		if !exists {
			designInfo.StaticFiles = append(designInfo.StaticFiles, response.DesignFile{
				Path:    fullPath,
				Remark:  "",
				Size:    files[i].Size,
				LastMod: files[i].LastMod,
			})
			hasChange = true
		}
	}
	// 对内容进行排序
	sort.Slice(designInfo.TplFiles, func(i, j int) bool {
		first, second := designInfo.TplFiles[i], designInfo.TplFiles[j]
		return first.Path < second.Path
	})
	// 对内容进行排序
	sort.Slice(designInfo.StaticFiles, func(i, j int) bool {
		first, second := designInfo.StaticFiles[i], designInfo.StaticFiles[j]
		return first.Path < second.Path
	})

	if hasChange {
		saveFile := designInfo
		_ = w.writeDesignInfo(&saveFile)
	}

	return &designInfo, nil
}

func (w *Website) GetDesignTemplateFiles(packageName string) ([]response.DesignFile, error) {

	basePath := w.RootPath + "template/" + packageName
	// 尝试读取模板文件
	files := readAllFiles(basePath)
	var templates = make([]response.DesignFile, 0, len(files))
	for i := range files {
		if strings.HasSuffix(files[i].Path, "config.json") || strings.HasSuffix(files[i].Path, "data.db") {
			continue
		}
		files[i].Path = strings.TrimPrefix(files[i].Path, basePath+"/")
		templates = append(templates, files[i])
	}

	return templates, nil
}

func (w *Website) UploadDesignZip(file io.ReaderAt, info *multipart.FileHeader, cover string) error {
	// 解压
	zipReader, err := zip.NewReader(file, info.Size)
	if err != nil {
		return err
	}

	packageName := strings.TrimSuffix(info.Filename, path.Ext(info.Filename))
	if !IsValidDesignPackageName(packageName) {
		return errors.New(w.Tr("InvalidPackageName"))
	}
	// 先尝试读取config.json
	tmpFile, err := zipReader.Open("template/config.json")
	var designInfo response.DesignPackage
	if err == nil {
		data, err := io.ReadAll(tmpFile)
		_ = tmpFile.Close()
		if err == nil {
			err = json.Unmarshal(data, &designInfo)
			if err == nil && designInfo.Package != "" {
				if !IsValidDesignPackageName(designInfo.Package) {
					return errors.New(w.Tr("InvalidPackageName"))
				}
				packageName = designInfo.Package
			}
		}
	}
	templateBase := filepath.Clean(w.RootPath + "template")
	staticBase := filepath.Clean(w.PublicPath + "static")
	packagePath, ok := resolveDesignPackageDir(templateBase, packageName)
	if !ok {
		return errors.New(w.Tr("InvalidPackageName"))
	}
	// 检查是否已经存在
	_, err = os.Stat(packagePath)
	if err == nil {
		// 已存在
		if cover == "cover" {
			// 覆盖
		} else {
			// 新名称
			i := 1
			for {
				candidate := packageName + strconv.Itoa(i)
				candidatePath, candidateOK := resolveDesignPackageDir(templateBase, candidate)
				if candidateOK {
					if _, statErr := os.Stat(candidatePath); statErr != nil {
						packageName = candidate
						packagePath = candidatePath
						break
					}
				}
				i++
			}
		}
	}
	templateRoot, ok := resolveDesignPackageDir(templateBase, packageName)
	if !ok {
		return errors.New(w.Tr("InvalidPackageName"))
	}
	staticRoot, ok := resolveDesignPackageDir(staticBase, packageName)
	if !ok {
		return errors.New(w.Tr("InvalidPackageName"))
	}

	for _, f := range zipReader.File {
		if f.FileInfo().IsDir() {
			continue
		}
		fileExt := filepath.Ext(f.Name)
		f.Name = strings.ReplaceAll(f.Name, "\\", "/")
		var realName string
		// 模板文件
		switch {
		case strings.HasPrefix(f.Name, "template/"):
			if fileExt != ".html" && fileExt != ".json" && fileExt != ".db" {
				continue
			}
			// 条目名由上传者控制，必须做越界校验（Zip Slip）
			joined, ok := joinArchivePath(templateRoot, strings.TrimPrefix(f.Name, "template/"))
			if !ok {
				continue
			}
			realName = joined
		// static
		case strings.HasPrefix(f.Name, "static/"):
			if !isAllowedDesignStaticExt(fileExt) {
				continue
			}
			joined, ok := joinArchivePath(staticRoot, strings.TrimPrefix(f.Name, "static/"))
			if !ok {
				continue
			}
			realName = joined
		default:
			continue
		}

		reader, err := f.Open()
		if err != nil {
			continue
		}
		_ = os.MkdirAll(filepath.Dir(realName), os.ModePerm)
		newFile, err := os.Create(realName)
		if err != nil {
			reader.Close()
			continue
		}
		_, err = io.Copy(newFile, reader)
		if err != nil {
			reader.Close()
			newFile.Close()
			continue
		}

		reader.Close()
		_ = newFile.Close()
	}
	designInfo.Package = packageName
	designInfo.Created = time.Now().Format("2006-01-02 15:04:05")
	_ = w.writeDesignInfo(&designInfo)
	// 仅需上传static部分
	// 上传到静态服务器
	_ = w.ReadAndSendLocalFiles(staticRoot)

	return nil
}

func (w *Website) CreateDesignZip(packageName string) (*bytes.Buffer, error) {
	buff := &bytes.Buffer{}

	archive := zip.NewWriter(buff)
	defer archive.Close()

	// 读取模板
	basePath := w.RootPath + "template/" + packageName
	// 尝试读取模板文件
	files, err := os.ReadDir(basePath)
	if err != nil {
		return nil, err
	}
	for _, info := range files {
		fullName := basePath + "/" + info.Name()
		file, err := os.Open(fullName)
		if err != nil {
			return nil, err
		}
		err = compress(file, "template", archive)
		if err != nil {
			return nil, err
		}
	}
	// 读取静态文件
	staticPath := w.PublicPath + "static/" + packageName
	files, err = os.ReadDir(staticPath)
	if err != nil {
		return nil, err
	}
	for _, info := range files {
		fullName := staticPath + "/" + info.Name()
		file, err := os.Open(fullName)
		if err != nil {
			return nil, err
		}
		err = compress(file, "static", archive)
		if err != nil {
			return nil, err
		}
	}

	return buff, nil
}

func compress(file *os.File, prefix string, zw *zip.Writer) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	defer file.Close()
	if strings.HasPrefix(info.Name(), ".") {
		return nil
	}
	if prefix != "" {
		prefix += "/"
	}
	if info.IsDir() {
		prefix = prefix + info.Name()
		fileInfos, err := file.Readdir(-1)
		if err != nil {
			return err
		}
		for _, fi := range fileInfos {
			f, err := os.Open(file.Name() + "/" + fi.Name())
			if err != nil {
				return err
			}
			err = compress(f, prefix, zw)
			if err != nil {
				return err
			}
		}
	} else {
		header, err := zip.FileInfoHeader(info)
		header.Name = prefix + header.Name
		header.Method = zip.Deflate
		if err != nil {
			return err
		}
		writer, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = io.Copy(writer, file)
		if err != nil {
			return err
		}
	}
	return nil
}

// allowedDesignStaticExt 模板包 static 目录允许的静态资源后缀。
//
// public/static/<pkg>/ 会被浏览器直接访问，只跳过 .php 挡不住 .phtml/.pht/.phar
// 等同样可被解析的后缀（与附件上传同源）。这里按模板实际会用到的资源类型列举，
// 未知后缀一律不落盘。
var allowedDesignStaticExt = map[string]bool{
	".html": true, ".htm": true, ".css": true, ".js": true, ".mjs": true,
	".map": true, ".json": true, ".xml": true, ".txt": true, ".md": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".svg": true, ".ico": true, ".avif": true, ".bmp": true, ".tiff": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
	".mp4": true, ".webm": true, ".mp3": true, ".wav": true, ".ogg": true,
	".pdf": true, ".zip": true,
}

func isAllowedDesignStaticExt(fileExt string) bool {
	ext := normalizeExt(fileExt)
	if ext == "" {
		return false
	}
	return allowedDesignStaticExt[ext]
}

// IsValidDesignPackageName 校验模板包名只包含安全字符。
// 包名会直接参与模板/静态目录拼接，不能包含路径分隔符、点号等字符。
func IsValidDesignPackageName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// resolveDesignPackageDir 解析 <base>/<packageName>，并保证结果是 base 的直接子目录。
// 包名来自上传者或配置文件时，.. 或带分隔符的包名会逃出 base。
func resolveDesignPackageDir(base, packageName string) (string, bool) {
	if packageName == "" || packageName == "." || packageName == ".." ||
		strings.ContainsAny(packageName, `/\\`) || filepath.IsAbs(packageName) {
		return "", false
	}
	base = filepath.Clean(base)
	dir := filepath.Join(base, packageName)
	if filepath.Dir(dir) != base {
		return "", false
	}
	return dir, true
}

// joinArchivePath 把 zip 条目名拼到目标目录下，并保证结果不越出该目录。
// 条目名由上传者控制，含 ../ 时会写到目标之外（Zip Slip）。
func joinArchivePath(root, rel string) (string, bool) {
	root = filepath.Clean(root)
	// 先归一成以 "/" 开头的形式再拼：Clean 会把 ../ 消解在根上，Join 之后无法越界。
	rel = filepath.Clean("/" + strings.ReplaceAll(rel, "\\", "/"))
	joined := filepath.Join(root, rel)
	if joined == root || !strings.HasPrefix(joined, root+string(filepath.Separator)) {
		return "", false
	}
	return joined, true
}

func (w *Website) UploadDesignFile(file multipart.File, info *multipart.FileHeader, packageName, fileType, filePath string) error {
	fileExt := filepath.Ext(info.Filename)
	// 静态资源不再用「只拦 .php」的黑名单：同目录下 .phtml/.pht/.phar 一样会被解析。
	if fileType == "static" && !isAllowedDesignStaticExt(fileExt) {
		return errors.New(w.Tr("NotAllowedToUploadThisFileType"))
	}

	designInfo, err := w.GetDesignInfo(packageName, false)
	if err != nil {
		return err
	}

	var realPath string
	if fileType == "static" {
		realPath = w.PublicPath + "static/" + designInfo.Package + "/" + filePath
		realPath = filepath.Clean(realPath)
		if !strings.HasPrefix(realPath, w.PublicPath+"static") {
			return errors.New(w.Tr("FileDoesNotExist"))
		}
	} else {
		if fileExt != ".html" && fileExt != ".zip" {
			return errors.New(w.Tr("PleaseUploadTheHtmlTemplate"))
		}
		realPath = w.RootPath + "template/" + designInfo.Package + "/" + filePath
		realPath = filepath.Clean(realPath)
		if !strings.HasPrefix(realPath, w.RootPath+"template") {
			return errors.New(w.Tr("FileDoesNotExist"))
		}
	}
	realPath = strings.TrimRight(realPath, "/")
	if fileExt == ".zip" {
		// 解压
		zipReader, err := zip.NewReader(file, info.Size)
		if err != nil {
			return err
		}
		for _, f := range zipReader.File {
			if f.FileInfo().IsDir() {
				continue
			}
			ext := filepath.Ext(f.Name)
			if fileType == "static" {
				if !isAllowedDesignStaticExt(ext) {
					continue
				}
			} else if ext != ".html" {
				continue
			}
			// 条目名由上传者控制：realFile 必须落在 realPath 之内。
			// 只用 HasPrefix(realFile, realPath) 挡不住「同前缀的兄弟目录」——
			// realPath=/app/public/static/pkg 时，条目 ../pkg-evil/x.html 落到
			// /app/public/static/pkg-evil/x.html，前缀照样匹配，文件写到了别的包目录。
			realFile, ok := library.SafeArchivePath(realPath, f.Name)
			if !ok {
				return errors.New(w.Tr("FileDoesNotExist"))
			}

			reader, err := f.Open()
			if err != nil {
				continue
			}
			_ = os.MkdirAll(filepath.Dir(realFile), os.ModePerm)
			newFile, err := os.Create(realFile)
			if err != nil {
				reader.Close()
				continue
			}
			_, err = io.Copy(newFile, reader)
			if err != nil {
				reader.Close()
				newFile.Close()
				continue
			}

			reader.Close()
			_ = newFile.Close()
		}
		if fileType == "static" {
			// 上传到静态服务器
			_ = w.ReadAndSendLocalFiles(realPath)
		}
	} else {
		// info.Filename 同样来自上传方的 multipart 头，不可信。
		realFile, ok := library.SafeArchivePath(realPath, info.Filename)
		if !ok {
			return errors.New(w.Tr("FileDoesNotExist"))
		}
		// 单独文件处理
		_ = os.MkdirAll(filepath.Dir(realFile), os.ModePerm)
		newFile, err := os.Create(realFile)
		if err != nil {
			return err
		}
		_, err = io.Copy(newFile, file)
		if err != nil {
			newFile.Close()
			return err
		}

		_ = newFile.Close()
		if fileType == "static" {
			remotePath := strings.TrimSuffix(realFile, w.PublicPath)
			// 上传到静态服务器
			_ = w.SyncHtmlCacheToStorage(realFile, remotePath)
		}
	}

	return nil
}

func (w *Website) GetDesignFileDetail(packageName, filePath, fileType string, scan bool) (*response.DesignFile, error) {
	designInfo, err := w.GetDesignInfo(packageName, false)
	if err != nil {
		return nil, errors.New(w.Tr("TemplateDoesNotExist"))
	}

	var designFileDetail response.DesignFile
	var exists = false
	if filePath == "" && len(designInfo.TplFiles) > 0 {
		filePath = designInfo.TplFiles[0].Path
	}
	if fileType == "static" {
		// 保存模板静态文件
		for i := range designInfo.StaticFiles {
			if designInfo.StaticFiles[i].Path == filePath {
				designFileDetail = designInfo.StaticFiles[i]
				exists = true
				break
			}
		}
	} else {
		for i := range designInfo.TplFiles {
			if designInfo.TplFiles[i].Path == filePath {
				designFileDetail = designInfo.TplFiles[i]
				exists = true
				break
			}
		}
	}

	var realPath string
	if fileType == "static" {
		// 资源
		realPath = w.PublicPath + "static/" + designInfo.Package + "/" + filePath
		realPath = filepath.Clean(realPath)
		if !strings.HasPrefix(realPath, w.PublicPath+"static") {
			return nil, errors.New(w.Tr("FileDoesNotExist"))
		}
	} else {
		realPath = w.RootPath + "template/" + designInfo.Package + "/" + filePath
		realPath = filepath.Clean(realPath)
		if !strings.HasPrefix(realPath, w.RootPath+"template") {
			return nil, errors.New(w.Tr("FileDoesNotExist"))
		}
	}

	_, err = os.Stat(realPath)
	if err != nil && os.IsNotExist(err) {
		return nil, errors.New(w.Tr("FileDoesNotExist"))
	}

	if !exists {
		designFileDetail = response.DesignFile{
			Path: filePath,
		}
	}

	if !scan {
		return &designFileDetail, nil
	}

	if fileType == "static" {
		return w.GetDesignStaticFileDetail(packageName, designFileDetail)
	}

	return w.GetDesignTplFileDetail(packageName, designFileDetail)
}

func (w *Website) GetDesignTplFileDetail(packageName string, designFileDetail response.DesignFile) (*response.DesignFile, error) {

	fullPath := w.RootPath + "template/" + packageName + "/" + designFileDetail.Path
	info, err := os.Stat(fullPath)
	if err != nil {
		return &designFileDetail, nil
	}

	data, err := os.ReadFile(fullPath)
	if err != nil {
		return &designFileDetail, nil
	}

	designFileDetail.LastMod = info.ModTime().Unix()
	designFileDetail.Content = string(data)

	return &designFileDetail, nil
}

func (w *Website) GetDesignStaticFileDetail(packageName string, designFileDetail response.DesignFile) (*response.DesignFile, error) {

	fullPath := w.PublicPath + "static/" + packageName + "/" + designFileDetail.Path
	info, err := os.Stat(fullPath)
	if err != nil {
		return &designFileDetail, nil
	}

	data, err := os.ReadFile(fullPath)

	designFileDetail.LastMod = info.ModTime().Unix()
	designFileDetail.Content = string(data)

	return &designFileDetail, nil
}

func (w *Website) GetDesignFileHistories(packageName, filePath, fileType string) []response.DesignFileHistory {
	designFileDetail, err := w.GetDesignFileDetail(packageName, filePath, fileType, false)
	if err != nil {
		return nil
	}

	// 读取 .history
	pathMd5 := library.Md5(designFileDetail.Path)
	historyPath := w.CachePath + ".history/" + packageName + "/" + pathMd5
	_, err = os.Stat(historyPath)
	if err != nil {
		return nil
	}

	files := readAllFiles(historyPath)
	var histories = make([]response.DesignFileHistory, 0, len(files))
	for i := range files {
		histories = append(histories, response.DesignFileHistory{
			Hash:    filepath.Base(files[i].Path),
			LastMod: files[i].LastMod,
			Size:    files[i].Size,
		})
	}
	// 按时间排序
	sort.Slice(histories, func(i, j int) bool {
		return histories[i].LastMod > histories[j].LastMod
	})

	return histories
}

func (w *Website) StoreDesignHistory(packageName string, filePath string, content []byte) error {
	pathMd5 := library.Md5(filePath)
	historyPath := w.CachePath + ".history/" + packageName + "/" + pathMd5
	historyHash := library.Md5Bytes(content)
	// 先判断目录是否存在
	_, err := os.Stat(historyPath)
	if err != nil && os.IsNotExist(err) {
		// 尝试创建目录
		err = os.MkdirAll(historyPath, os.ModePerm)
		if err != nil {
			return err
		}
	}
	// 开始写入文件
	err = os.WriteFile(historyPath+"/"+historyHash, content, os.ModePerm)

	return err
}

func (w *Website) DeleteDesignHistoryFile(packageName, filePath, historyHash, fileType string) error {
	designFileDetail, err := w.GetDesignFileDetail(packageName, filePath, fileType, false)
	if err != nil {
		return err
	}

	histories := w.GetDesignFileHistories(packageName, filePath, fileType)
	var exists = false
	for i := range histories {
		if histories[i].Hash == historyHash {
			exists = true
		}
	}
	if !exists {
		return nil
	}

	pathMd5 := library.Md5(designFileDetail.Path)
	historyPath := w.CachePath + ".history/" + packageName + "/" + pathMd5 + "/" + historyHash

	_, err = os.Stat(historyPath)
	if err != nil {
		return nil
	}

	err = os.Remove(historyPath)
	if err != nil {
		return err
	}

	return nil
}

func (w *Website) GetDesignFileHistoryInfo(packageName, filePath, historyHash, fileType string) (string, error) {
	designFileDetail, err := w.GetDesignFileDetail(packageName, filePath, fileType, false)
	if err != nil {
		return "", err
	}

	histories := w.GetDesignFileHistories(packageName, filePath, fileType)
	var exists = false
	for i := range histories {
		if histories[i].Hash == historyHash {
			exists = true
		}
	}
	if !exists {
		return "", errors.New(w.Tr("NoHistoryFound"))
	}

	pathMd5 := library.Md5(designFileDetail.Path)
	historyPath := w.CachePath + ".history/" + packageName + "/" + pathMd5 + "/" + historyHash

	buf, err := os.ReadFile(historyPath)
	if err != nil {
		return "", err
	}

	return string(buf), nil
}

func (w *Website) RestoreDesignFile(packageName, filePath, historyHash, fileType string) error {
	designFileDetail, err := w.GetDesignFileDetail(packageName, filePath, fileType, false)
	if err != nil {
		return err
	}

	histories := w.GetDesignFileHistories(packageName, filePath, fileType)
	var exists = false
	for i := range histories {
		if histories[i].Hash == historyHash {
			exists = true
		}
	}
	if !exists {
		return errors.New(w.Tr("NoHistoryFound"))
	}

	pathMd5 := library.Md5(designFileDetail.Path)
	historyPath := w.CachePath + ".history/" + packageName + "/" + pathMd5 + "/" + historyHash

	var fullPath string
	// 保存html模板
	if fileType == "static" {
		// 保存模板静态文件
		fullPath = w.PublicPath + "static/" + packageName + "/" + designFileDetail.Path
	} else {
		fullPath = w.RootPath + "template/" + packageName + "/" + designFileDetail.Path
	}

	_, err = os.Stat(historyPath)
	if err != nil {
		return err
	}

	err = os.Rename(historyPath, fullPath)
	if err != nil {
		return err
	}
	if fileType == "static" {
		remotePath := strings.TrimSuffix(fullPath, w.PublicPath)
		// 上传到静态服务器
		_ = w.SyncHtmlCacheToStorage(fullPath, remotePath)
	}
	return nil
}

func (w *Website) DeleteDesignFile(packageName, filePath, fileType string) error {
	// 先验证文件名是否合法
	designInfo, err := w.GetDesignInfo(packageName, false)
	if err != nil {
		return errors.New(w.Tr("TemplateDoesNotExist"))
	}

	if fileType == "static" {
		// 保存模板静态文件
		for i := range designInfo.StaticFiles {
			if designInfo.StaticFiles[i].Path == filePath {
				designInfo.StaticFiles = append(designInfo.StaticFiles[:i], designInfo.StaticFiles[i+1:]...)
				break
			}
		}
	} else {
		for i := range designInfo.TplFiles {
			if designInfo.TplFiles[i].Path == filePath {
				designInfo.TplFiles = append(designInfo.TplFiles[:i], designInfo.TplFiles[i+1:]...)
				break
			}
		}
	}

	// 删除物理文件
	var basePath string
	if fileType == "static" {
		// 静态文件
		basePath = w.PublicPath + "static/" + packageName
	} else {
		basePath = w.RootPath + "template/" + packageName
	}
	fullPath := basePath + "/" + filePath
	_ = os.Remove(fullPath)

	pathMd5 := library.Md5(filePath)
	historyPath := w.CachePath + ".history/" + packageName + "/" + pathMd5
	_, err = os.Stat(historyPath)
	if err == nil {
		_ = os.RemoveAll(historyPath)
	}
	// 更新文件
	err = w.writeDesignInfo(designInfo)

	return nil
}

func (w *Website) SaveDesignFile(req request.SaveDesignFileRequest) error {
	// 先验证文件名是否合法
	designInfo, err := w.GetDesignInfo(req.Package, false)
	if err != nil {
		return errors.New(w.Tr("TemplateDoesNotExist"))
	}

	// 先检查文件是否存在
	var basePath string
	if req.Type == "static" {
		basePath = w.PublicPath + "static" + string(filepath.Separator) + designInfo.Package + string(filepath.Separator)
	} else {
		basePath = w.RootPath + "template" + string(filepath.Separator) + designInfo.Package + string(filepath.Separator)
	}
	fullPath := basePath + req.Path
	fullPath = filepath.Clean(fullPath)
	if !strings.HasPrefix(fullPath, basePath) {
		return errors.New(w.Tr("FileDoesNotExist"))
	}

	if req.UpdateContent {
		// 修改内容
		if req.Type == "static" {
			return w.SaveDesignStaticFile(req)
		}
		// 保存模板静态文件
		return w.SaveDesignTplFile(req)
	} else {
		// 修改备注名称等
		var designFileDetail response.DesignFile
		var existsIndex = -1
		if req.Type == "static" {
			for i := range designInfo.StaticFiles {
				if designInfo.StaticFiles[i].Path == req.Path {
					designFileDetail = designInfo.StaticFiles[i]
					existsIndex = i
					break
				}
			}
		} else {
			for i := range designInfo.TplFiles {
				if designInfo.TplFiles[i].Path == req.Path {
					designFileDetail = designInfo.TplFiles[i]
					existsIndex = i
					break
				}
			}
		}
		// 如果进行了重命名
		if req.RenamePath != "" && req.RenamePath != req.Path {
			newPath := basePath + req.RenamePath
			newPath = filepath.Clean(newPath)
			if !strings.HasPrefix(newPath, basePath) {
				return errors.New(w.Tr("FileDoesNotExist"))
			}
			req.Path = strings.TrimPrefix(newPath, basePath)
			// 移动
			_, err = os.Stat(fullPath)
			if err != nil {
				return err
			}
			_ = os.MkdirAll(filepath.Dir(newPath), os.ModePerm)
			err = os.Rename(fullPath, newPath)
			if err != nil {
				return err
			}
			designFileDetail.Path = req.RenamePath
			if req.Type == "static" {
				remotePath := strings.TrimSuffix(newPath, w.PublicPath)
				// 上传到静态服务器
				_ = w.SyncHtmlCacheToStorage(newPath, remotePath)
			}
		}
		//
		if existsIndex == -1 {
			if req.Remark != "" {
				// 写入文件
				designFileDetail = response.DesignFile{
					Path:    req.Path,
					Remark:  req.Remark,
					Content: "",
					LastMod: 0,
				}
				if req.Type != "static" {
					designInfo.TplFiles = append(designInfo.TplFiles, designFileDetail)
				} else {
					designInfo.StaticFiles = append(designInfo.StaticFiles, designFileDetail)
				}
			}
		} else {
			designFileDetail.Remark = req.Remark
			if req.Type != "static" {
				designInfo.TplFiles[existsIndex] = designFileDetail
			} else {
				designInfo.StaticFiles[existsIndex] = designFileDetail
			}
		}
		// 更新文件
		err = w.writeDesignInfo(designInfo)
		if req.Type == "static" {
			remotePath := strings.TrimSuffix(fullPath, w.PublicPath)
			// 上传到静态服务器
			_ = w.SyncHtmlCacheToStorage(fullPath, remotePath)
		}

		return err
	}
}

func (w *Website) CopyDesignFile(req request.CopyDesignFileRequest) error {
	if req.NewPath == "" && req.NewPath == req.Path {
		return errors.New(w.Tr("TheNewFileNameIsTheSameAsTheCopiedFile"))
	}
	// 先验证文件名是否合法
	designInfo, err := w.GetDesignInfo(req.Package, false)
	if err != nil {
		return errors.New(w.Tr("TemplateDoesNotExist"))
	}
	// 先检查文件是否存在
	var basePath string
	if req.Type == "static" {
		basePath = w.PublicPath + "static" + string(filepath.Separator) + req.Package + string(filepath.Separator)
	} else {
		basePath = w.RootPath + "template" + string(filepath.Separator) + req.Package + string(filepath.Separator)
	}
	fullPath := basePath + req.Path
	fullPath = filepath.Clean(fullPath)
	if !strings.HasPrefix(fullPath, basePath) {
		return errors.New(w.Tr("FileDoesNotExist"))
	}

	// 修改备注名称等
	var designFileDetail response.DesignFile
	var existsIndex = -1
	if req.Type == "static" {
		for i := range designInfo.StaticFiles {
			if designInfo.StaticFiles[i].Path == req.NewPath {
				designFileDetail = designInfo.StaticFiles[i]
				existsIndex = i
				break
			}
		}
	} else {
		for i := range designInfo.TplFiles {
			if designInfo.TplFiles[i].Path == req.NewPath {
				designFileDetail = designInfo.TplFiles[i]
				existsIndex = i
				break
			}
		}
	}
	if existsIndex != -1 {
		// 文件已存在
		return errors.New(w.Tr("TheNewFileAlreadyExists"))
	}
	// 如果进行了重命名
	newPath := basePath + req.NewPath
	newPath = filepath.Clean(newPath)
	if !strings.HasPrefix(newPath, basePath) {
		return errors.New(w.Tr("FileDoesNotExist"))
	}
	req.Path = strings.TrimPrefix(newPath, basePath)
	// 开始复制
	_ = os.MkdirAll(filepath.Dir(newPath), os.ModePerm)
	oldFile, err := os.ReadFile(fullPath)
	if err != nil {
		return err
	}
	err = os.WriteFile(newPath, oldFile, os.ModePerm)
	if err != nil {
		return err
	}
	//
	// 写入文件
	designFileDetail = response.DesignFile{
		Path:    req.NewPath,
		Remark:  req.Remark,
		Content: "",
		LastMod: 0,
	}
	if req.Type != "static" {
		designInfo.TplFiles = append(designInfo.TplFiles, designFileDetail)
	} else {
		designInfo.StaticFiles = append(designInfo.StaticFiles, designFileDetail)
	}
	// 更新文件
	err = w.writeDesignInfo(designInfo)
	if req.Type == "static" {
		remotePath := strings.TrimSuffix(newPath, w.PublicPath)
		// 上传到静态服务器
		_ = w.SyncHtmlCacheToStorage(newPath, remotePath)
	}

	return err
}

func (w *Website) writeDesignInfo(designInfo *response.DesignPackage) error {
	if designInfo == nil {
		return errors.New(w.Tr("InvalidPackageName"))
	}
	// 更新文件
	basePath, ok := resolveDesignPackageDir(filepath.Clean(w.RootPath+"template"), designInfo.Package)
	if !ok {
		return errors.New(w.Tr("InvalidPackageName"))
	}
	baseStaticPath, ok := resolveDesignPackageDir(filepath.Clean(w.PublicPath+"static"), designInfo.Package)
	if !ok {
		return errors.New(w.Tr("InvalidPackageName"))
	}
	configFile := filepath.Join(basePath, "config.json")
	tplPrefix := basePath + string(filepath.Separator)
	staticPrefix := baseStaticPath + string(filepath.Separator)
	// 保存之前，清理只记录有remark的文件到列表
	var newFiles []response.DesignFile
	for i := range designInfo.TplFiles {
		if designInfo.TplFiles[i].Remark != "" {
			_, err := os.Stat(tplPrefix + designInfo.TplFiles[i].Path)
			if err != nil || !os.IsNotExist(err) {
				newFiles = append(newFiles, designInfo.TplFiles[i])
			}
		}
	}
	designInfo.TplFiles = newFiles

	var newStaticFiles []response.DesignFile
	for i := range designInfo.StaticFiles {
		if designInfo.StaticFiles[i].Remark != "" {
			_, err := os.Stat(staticPrefix + designInfo.StaticFiles[i].Path)
			if err != nil || !os.IsNotExist(err) {
				newStaticFiles = append(newStaticFiles, designInfo.StaticFiles[i])
			}
		}
	}
	designInfo.StaticFiles = newStaticFiles

	buf, err := json.MarshalIndent(designInfo, "", "\t")
	if err == nil {
		// 解析失败
		err = os.WriteFile(configFile, buf, os.ModePerm)
	}

	return err
}

func (w *Website) SaveDesignTplFile(req request.SaveDesignFileRequest) error {
	// 不能越级到上级
	basePath := w.RootPath + "template" + string(filepath.Separator) + req.Package + string(filepath.Separator)
	fullPath := basePath + req.Path
	fullPath = filepath.Clean(fullPath)
	if !strings.HasPrefix(fullPath, basePath) {
		return errors.New(w.Tr("FileDoesNotExist"))
	}

	// 尝试创建历史记录
	_, err := os.Stat(fullPath)
	if err == nil {
		// 文件存在，验证内容的md5, 如果一致，就不保存
		oldBytes, _ := os.ReadFile(fullPath)
		oldMd5 := library.Md5Bytes(oldBytes)
		newMd5 := library.Md5(req.Content)

		if oldMd5 == newMd5 {
			if req.Content != "" {
				// MD5 一致, 直接返回
				return nil
			}
		} else {
			// 否则，写入历史记录文件
			_ = w.StoreDesignHistory(req.Package, req.Path, oldBytes)
			// 写入历史失败不报错
		}
	} else {
		// 文件不存在
		filePath := filepath.Dir(fullPath)
		_, err = os.Stat(filePath)
		if os.IsNotExist(err) {
			_ = os.MkdirAll(filePath, os.ModePerm)
		}
	}

	err = os.WriteFile(fullPath, []byte(req.Content), os.ModePerm)
	if err != nil {
		return err
	}
	// 清理 HTML 缓存，避免 iframe 刷新命中旧缓存
	w.RemoveHtmlCache()

	return nil
}

func (w *Website) SaveDesignStaticFile(req request.SaveDesignFileRequest) error {
	// 不能越级到上级
	basePath := w.PublicPath + "static" + string(filepath.Separator) + req.Package + string(filepath.Separator)
	fullPath := basePath + req.Path
	fullPath = filepath.Clean(fullPath)
	if !strings.HasPrefix(fullPath, basePath) {
		return errors.New(w.Tr("FileDoesNotExist"))
	}

	// 尝试创建历史记录
	_, err := os.Stat(fullPath)
	if err == nil {
		// 文件存在，验证内容的md5, 如果一致，就不保存
		oldBytes, _ := os.ReadFile(fullPath)
		oldMd5 := library.Md5Bytes(oldBytes)
		newMd5 := library.Md5(req.Content)

		if oldMd5 == newMd5 {
			if req.Content != "" {
				// MD5 一致, 直接返回
				return nil
			}
		} else {
			// 否则，写入历史记录文件
			_ = w.StoreDesignHistory(req.Package, req.Path, oldBytes)
			// 写入历史失败不报错
		}
	} else {
		// 文件不存在
		filePath := filepath.Dir(fullPath)
		_, err = os.Stat(filePath)
		if os.IsNotExist(err) {
			_ = os.MkdirAll(filePath, os.ModePerm)
		}
	}

	err = os.WriteFile(fullPath, []byte(req.Content), os.ModePerm)
	if err != nil {
		return err
	}
	// 更新文件
	if req.Type == "static" {
		remotePath := strings.TrimSuffix(fullPath, w.PublicPath)
		// 上传到静态服务器
		_ = w.SyncHtmlCacheToStorage(fullPath, remotePath)
	}
	// 清理 HTML 缓存，避免 iframe 刷新命中旧缓存（静态文件改动同样会影响缓存）
	w.RemoveHtmlCache()
	return nil
}

func (w *Website) RestoreDesignData(packageName string) error {
	w2 := GetWebsite(w.Id)
	dataPath := w.RootPath + "template/" + packageName + "/data.db"
	_, err := os.Stat(dataPath)
	if err != nil {
		return errors.New(w.Tr("NoDataToInitialize"))
	}

	zipReader, err := zip.OpenReader(dataPath)
	if err != nil {
		return errors.New(w.Tr("FailedToReadData"))
	}
	defer zipReader.Close()

	settings, err := zipReader.Open("settings")
	if err == nil {
		w2.restoreSingleData("settings", settings)
	}
	modules, err := zipReader.Open("modules")
	if err == nil {
		w2.restoreSingleData("modules", modules)
	}
	// 需要先处理 settings 和 modules，再开始处理其他表
	for _, f := range zipReader.File {
		if f.FileInfo().IsDir() || f.Name == "settings" || f.Name == "modules" {
			continue
		}
		reader, err := f.Open()
		if err != nil {
			continue
		}
		w2.restoreSingleData(f.Name, reader)
		reader.Close()
	}
	// PostgreSQL 的序列不会因显式 ID INSERT 自动推进，恢复演示数据后必须
	// 补齐，否则后续新建分类/文档会撞上已存在的 ID（主键冲突）。
	if err := dialect.SyncSerialSequences(w2.DB); err != nil {
		return err
	}
	// 更新缓存
	w2.Cache.CleanAll()
	return nil
}

// restoreSingleData
//
//	anchors              []model.Anchor
//	anchorData           []model.AnchorData
//	archives             []model.Archive
//	archiveData          []model.ArchiveData
//	attachments          []model.Attachment
//	categories           []model.Category
//	archiveCategories    []model.ArchiveCategory
//	archiveRelations     []model.ArchiveRelation
//	archiveFlags         []model.ArchiveFlag
//	comments             []model.Comment
//	guestbooks           []model.Guestbook
//	keywords             []model.Keyword
//	links                []model.Link
//	materials            []model.Material
//	materialCategories   []model.MaterialCategory
//	materialData         []model.MaterialData
//	modules              []model.Module
//	navs                 []model.Nav
//	navTypes             []model.NavType
//	redirects            []model.Redirect
//	settings             []model.Setting
//	tags                 []model.Tag
//	tagData              []model.TagData
//	tagContents          []model.TagContent
//	userGroups           []model.UserGroup
//	places               []model.Place
//	geoBusinesses        []model.GeoBusiness
//	geoRegions           []model.GeoRegion
//	placePublishTasks    []backupPlacePublishTaskConfig
func (w *Website) restoreSingleData(name string, reader io.ReadCloser) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return
	}
	if name == "settings" {
		var settings []model.Setting
		err = json.Unmarshal(data, &settings)
		if err != nil {
			return
		}
		for _, v := range settings {
			// 处理system,防止域名覆盖
			if v.Key == SystemSettingKey {
				var systemSetting config.SystemConfig
				_ = json.Unmarshal([]byte(v.Value), &systemSetting)
				systemSetting.TemplateName = w.System.TemplateName
				systemSetting.BaseUrl = w.System.BaseUrl
				systemSetting.FrontUrl = w.System.FrontUrl
				systemSetting.MobileUrl = w.System.MobileUrl
				systemSetting.AdminUrl = w.System.AdminUrl
				buf, err := json.Marshal(systemSetting)
				if err == nil {
					v.Value = string(buf)
				}
			} else if v.Key == StorageSettingKey || v.Key == ImportApiSettingKey || v.Key == AnqiSettingKey ||
				// ⚠️ 短信配置必须跳过（裁决 R25）：导出侧 design.go:1771 已把
				// SmsSettingKey 排除在模板包之外，但**导入侧**没堵 —— 第三方模板包
				// 若携带 sms 行，这里会以 OnConflict{UpdateAll:true} 覆盖本站的
				// AK/SK/签名/场景模板，把 OTP 引到攻击者自己的 Twilio 账号。
				// 合法导出的包不含该键，故跳过不会丢数据。
				v.Key == SmsSettingKey {
				continue
			}
			// settings 的主键是 key，不是 id。
			dialect.UpsertAll(w.DB, &v, "key")
		}
		w.InitSetting()
	} else if name == "modules" {
		var modules []model.Module
		err = json.Unmarshal(data, &modules)
		if err != nil {
			return
		}
		for _, v := range modules {
			// 旧模板包没有 kind 字段，而这里是 OnConflict{UpdateAll: true}——
			// 直接导入会把现有模型的类型刷成空串（空串归一成 article，
			// 产品模型当场退化成文章）。按表名兜底。
			if v.Kind != model.ModuleKindArticle && v.Kind != model.ModuleKindProduct {
				if v.TableName == "product" {
					v.Kind = model.ModuleKindProduct
				} else {
					v.Kind = model.ModuleKindArticle
				}
			}
			v.Database = w.Mysql.Database
			dialect.UpsertAll(w.DB, &v, "id")
			// 更新模型数据
			tplPath := w.GetTemplateDir() + "/" + v.TableName
			v.Migrate(w.DB, tplPath, true)
		}
		w.DeleteCacheModules()
	} else if name == "categories" {
		var categories []model.Category
		err = json.Unmarshal(data, &categories)
		if err != nil {
			return
		}
		for _, v := range categories {
			dialect.UpsertAll(w.DB, &v, "id")
		}
		w.DeleteCacheCategories()
	} else if name == "archives" {
		var archives []model.Archive
		err = json.Unmarshal(data, &archives)
		if err != nil {
			return
		}
		for _, v := range archives {
			// archive 还有 附加表数据
			if v.Extra != nil {
				module, err := w.GetModuleById(v.ModuleId)
				if err == nil {
					extraFields := map[string]interface{}{
						"id": v.Id,
					}
					for ek, ev := range v.Extra {
						extraFields[ek] = ev.Value
					}
					// 先检查是否存在
					var existsId uint
					w.DB.Table(module.TableName).Where(dialect.Q(w.DB, "`id` = ?"), v.Id).Pluck("id", &existsId)
					if existsId > 0 {
						// 已存在
						w.DB.Table(module.TableName).Where(dialect.Q(w.DB, "`id` = ?"), v.Id).Updates(extraFields)
					} else {
						// 新建
						extraFields["id"] = v.Id
						w.DB.Table(module.TableName).Where(dialect.Q(w.DB, "`id` = ?"), v.Id).Create(extraFields)
					}
				}
			}
			dialect.UpsertAll(w.DB, &v, "id")
		}
		w.DeleteCacheFixedLinks()
	} else if name == "archiveData" {
		var archiveData []model.ArchiveData
		err = json.Unmarshal(data, &archiveData)
		if err != nil {
			return
		}
		for _, v := range archiveData {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "archiveCategories" {
		var archiveCategories []model.ArchiveCategory
		err = json.Unmarshal(data, &archiveCategories)
		if err != nil {
			return
		}
		for _, v := range archiveCategories {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "archiveRelations" {
		var archiveRelations []model.ArchiveRelation
		err = json.Unmarshal(data, &archiveRelations)
		if err != nil {
			return
		}
		for _, v := range archiveRelations {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "archiveFlags" {
		var archiveFlags []model.ArchiveFlag
		err = json.Unmarshal(data, &archiveFlags)
		if err != nil {
			return
		}
		for _, v := range archiveFlags {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "tags" {
		var tags []model.Tag
		err = json.Unmarshal(data, &tags)
		if err != nil {
			return
		}
		for _, v := range tags {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "tagData" {
		var tagData []model.TagData
		err = json.Unmarshal(data, &tagData)
		if err != nil {
			return
		}
		for _, v := range tagData {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "tagContents" {
		var tagContents []model.TagContent
		err = json.Unmarshal(data, &tagContents)
		if err != nil {
			return
		}
		for _, v := range tagContents {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "anchors" {
		var anchors []model.Anchor
		err = json.Unmarshal(data, &anchors)
		if err != nil {
			return
		}
		for _, v := range anchors {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "anchorData" {
		var anchorData []model.AnchorData
		err = json.Unmarshal(data, &anchorData)
		if err != nil {
			return
		}
		for _, v := range anchorData {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "attachments" {
		var attachments []model.Attachment
		err = json.Unmarshal(data, &attachments)
		if err != nil {
			return
		}
		for _, v := range attachments {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "comments" {
		var comments []model.Comment
		err = json.Unmarshal(data, &comments)
		if err != nil {
			return
		}
		for _, v := range comments {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "guestbooks" {
		var guestbooks []model.Guestbook
		err = json.Unmarshal(data, &guestbooks)
		if err != nil {
			return
		}
		for _, v := range guestbooks {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "keywords" {
		var keywords []model.Keyword
		err = json.Unmarshal(data, &keywords)
		if err != nil {
			return
		}
		for _, v := range keywords {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "links" {
		var links []model.Link
		err = json.Unmarshal(data, &links)
		if err != nil {
			return
		}
		for _, v := range links {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "materials" {
		var materials []model.Material
		err = json.Unmarshal(data, &materials)
		if err != nil {
			return
		}
		for _, v := range materials {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "materialCategories" {
		var materialCategories []model.MaterialCategory
		err = json.Unmarshal(data, &materialCategories)
		if err != nil {
			return
		}
		for _, v := range materialCategories {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "materialData" {
		var materialData []model.MaterialData
		err = json.Unmarshal(data, &materialData)
		if err != nil {
			return
		}
		for _, v := range materialData {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "navTypes" {
		var navTypes []model.NavType
		err = json.Unmarshal(data, &navTypes)
		if err != nil {
			return
		}
		for _, v := range navTypes {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "navs" {
		var navs []model.Nav
		err = json.Unmarshal(data, &navs)
		if err != nil {
			return
		}
		for _, v := range navs {
			dialect.UpsertAll(w.DB, &v, "id")
		}
		w.DeleteCacheNavs()
	} else if name == "redirects" {
		var redirects []model.Redirect
		err = json.Unmarshal(data, &redirects)
		if err != nil {
			return
		}
		for _, v := range redirects {
			dialect.UpsertAll(w.DB, &v, "id")
		}
		w.DeleteCacheRedirects()
	} else if name == "userGroups" {
		var userGroups []model.UserGroup
		err = json.Unmarshal(data, &userGroups)
		if err != nil {
			return
		}
		for _, v := range userGroups {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "places" {
		var places []model.Place
		err = json.Unmarshal(data, &places)
		if err != nil {
			return
		}
		for _, v := range places {
			dialect.UpsertAll(w.DB, &v, "id")
		}
		w.DeleteCachePlaces()
	} else if name == "geoBusinesses" {
		var businesses []model.GeoBusiness
		err = json.Unmarshal(data, &businesses)
		if err != nil {
			return
		}
		for _, v := range businesses {
			dialect.UpsertAll(w.DB, &v, "id")
		}
	} else if name == "geoRegions" {
		var regions []model.GeoRegion
		err = json.Unmarshal(data, &regions)
		if err != nil {
			return
		}
		for _, v := range regions {
			dialect.UpsertAll(w.DB, &v, "id")
		}
		w.DeleteCacheRegions()
	} else if name == "placePublishTasks" {
		var tasks []backupPlacePublishTaskConfig
		err = json.Unmarshal(data, &tasks)
		if err != nil {
			return
		}
		for _, v := range tasks {
			// 自定义结构体推断不出表名，必须显式指定；用 UpdateAll 只覆盖配置列，
			// 目标站点已有的游标/计数等运行时字段不动。
			// 自定义结构体推断不出表名，必须显式指定；用 UpdateAll 只覆盖配置列，
			// 目标站点已有的游标/计数等运行时字段不动。冲突键是模型主键 id。
			dialect.UpsertAll(w.DB.Table("place_publish_tasks"), &v, "id")
		}
	} else {
		name = strings.ReplaceAll(name, "\\", "/")
		realFile := w.PublicPath + name

		_ = os.MkdirAll(filepath.Dir(realFile), os.ModePerm)
		os.WriteFile(realFile, data, os.ModePerm)
	}
}

func (w *Website) BackupDesignData(packageName string) error {
	dataPath := w.RootPath + "template/" + packageName + "/data.db"
	zipFile, err := os.Create(dataPath)
	if err != nil {
		return err
	}
	defer zipFile.Close()
	zw := zip.NewWriter(zipFile)
	defer zw.Close()

	// 每项数据不超过500条
	var maxLimit = 500

	// 开始逐个写入数据
	var anchors []model.Anchor
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&anchors)
	if len(anchors) > 0 {
		_ = w.writeDataToZip("anchors", anchors, zw)
		var anchorIds = make([]uint, 0, len(anchors))
		for i := range anchors {
			anchorIds = append(anchorIds, anchors[i].Id)
		}
		var anchorData []model.AnchorData
		w.DB.Where(dialect.Q(w.DB, "`anchor_id` IN(?)"), anchorIds).Find(&anchorData)
		if len(anchorData) > 0 {
			_ = w.writeDataToZip("anchorData", anchorData, zw)
		}
	}
	var archives []model.Archive
	w.DB.Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&archives)
	if len(archives) > 0 {
		var archiveIds = make([]int64, 0, len(archives))
		for i := range archives {
			archiveIds = append(archiveIds, archives[i].Id)
			extras := w.GetArchiveExtra(archives[i].ModuleId, archives[i].Id, false)
			archives[i].Extra = make(map[string]config.CustomField, len(extras))
			for j := range extras {
				archives[i].Extra[j] = *extras[j]
			}
		}
		_ = w.writeDataToZip("archives", archives, zw)
		var archiveData []model.ArchiveData
		w.DB.Where(dialect.Q(w.DB, "`id` IN(?)"), archiveIds).Find(&archiveData)
		if len(archiveData) > 0 {
			_ = w.writeDataToZip("archiveData", archiveData, zw)
		}
		// 文档关联分类
		var archiveCategories []model.ArchiveCategory
		w.DB.Where(dialect.Q(w.DB, "`archive_id` IN(?)"), archiveIds).Find(&archiveCategories)
		if len(archiveCategories) > 0 {
			_ = w.writeDataToZip("archiveCategories", archiveCategories, zw)
		}
		var archiveRelations []model.ArchiveRelation
		w.DB.Where(dialect.Q(w.DB, "`archive_id` IN(?)"), archiveIds).Find(&archiveRelations)
		if len(archiveRelations) > 0 {
			_ = w.writeDataToZip("archiveRelations", archiveRelations, zw)
		}
		var archiveFlags []model.ArchiveFlag
		w.DB.Where(dialect.Q(w.DB, "`archive_id` IN(?)"), archiveIds).Find(&archiveFlags)
		if len(archiveFlags) > 0 {
			_ = w.writeDataToZip("archiveFlags", archiveFlags, zw)
		}
	}
	var attachments []model.Attachment
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&attachments)
	if len(attachments) > 0 {
		_ = w.writeDataToZip("attachments", attachments, zw)
		for i := range attachments {
			// read file from local, real file and thumb file
			fullPath := w.PublicPath + attachments[i].FileLocation
			_ = w.writeFileToZip(attachments[i].FileLocation, fullPath, zw)
			// thumb file
			thumbName := filepath.Dir(attachments[i].FileLocation) + "/thumb_" + filepath.Base(attachments[i].FileLocation)
			thumbPath := w.PublicPath + thumbName
			_ = w.writeFileToZip(thumbName, thumbPath, zw)
		}
	}
	var categories []model.Category
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&categories)
	if len(categories) > 0 {
		_ = w.writeDataToZip("categories", categories, zw)
	}
	var comments []model.Comment
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&comments)
	if len(comments) > 0 {
		_ = w.writeDataToZip("comments", comments, zw)
	}
	var guestbooks []model.Guestbook
	w.DB.Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&guestbooks)
	if len(guestbooks) > 0 {
		_ = w.writeDataToZip("guestbooks", guestbooks, zw)
	}
	var keywords []model.Keyword
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&keywords)
	if len(keywords) > 0 {
		_ = w.writeDataToZip("keywords", keywords, zw)
	}
	var links []model.Link
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&links)
	if len(links) > 0 {
		_ = w.writeDataToZip("links", links, zw)
	}
	var materials []model.Material
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&materials)
	if len(materials) > 0 {
		_ = w.writeDataToZip("materials", materials, zw)
		var materialIds = make([]uint, 0, len(materials))
		for i := range materials {
			materialIds = append(materialIds, materials[i].Id)
		}
		var materialData []model.MaterialData
		w.DB.Where(dialect.Q(w.DB, "`material_id` IN(?)"), materialIds).Find(&materialData)
		if len(materialData) > 0 {
			_ = w.writeDataToZip("materialData", materialData, zw)
		}
	}
	var materialCategories []model.MaterialCategory
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&materialCategories)
	if len(materialCategories) > 0 {
		_ = w.writeDataToZip("materialCategories", materialCategories, zw)
	}
	var modules []model.Module
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&modules)
	if len(modules) > 0 {
		_ = w.writeDataToZip("modules", modules, zw)
	}
	var navs []model.Nav
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&navs)
	if len(navs) > 0 {
		_ = w.writeDataToZip("navs", navs, zw)
	}
	var navTypes []model.NavType
	w.DB.Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&navTypes)
	if len(navTypes) > 0 {
		_ = w.writeDataToZip("navTypes", navTypes, zw)
	}
	var redirects []model.Redirect
	w.DB.Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&redirects)
	if len(redirects) > 0 {
		_ = w.writeDataToZip("redirects", redirects, zw)
	}
	var settings []model.Setting
	w.DB.Where(dialect.Q(w.DB, "`key` NOT IN(?)"), []string{SendmailSettingKey, SmsSettingKey, ImportApiSettingKey, StorageSettingKey, PaySettingKey, WeappSettingKey, WechatSettingKey, AnqiSettingKey, CacheTypeKey, LastRunVersionKey, GoogleAuthSettingKey, AkismetSettingKey, TranslateSettingKey, AiGenerateSettingKey, HtmlCacheSettingKey, FulltextSettingKey, PushSettingKey}).Find(&settings)
	if len(settings) > 0 {
		_ = w.writeDataToZip("settings", settings, zw)
	}
	var tags []model.Tag
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&tags)
	if len(tags) > 0 {
		_ = w.writeDataToZip("tags", tags, zw)
		var tagIds = make([]uint, 0, len(tags))
		for i := range tags {
			tagIds = append(tagIds, tags[i].Id)
		}
		var tagData []model.TagData
		w.DB.Where(dialect.Q(w.DB, "`tag_id` IN(?)"), tagIds).Find(&tagData)
		if len(tagData) > 0 {
			_ = w.writeDataToZip("tagData", tagData, zw)
		}
		var tagContents []model.TagContent
		w.DB.Where(dialect.Q(w.DB, "`id` IN(?)"), tagIds).Find(&tagContents)
		if len(tagContents) > 0 {
			_ = w.writeDataToZip("tagContents", tagContents, zw)
		}
	}
	var userGroups []model.UserGroup
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&userGroups)
	if len(userGroups) > 0 {
		_ = w.writeDataToZip("userGroups", userGroups, zw)
	}
	var places []model.Place
	// 批量建站默认落草稿态（placeBatch.go 的 batchPlaceRequest），
	// 只导 status=1 会把整批站群漏掉，这里不限状态。
	w.DB.Order(dialect.Q(w.DB, "`id` desc")).Limit(maxLimit).Find(&places)
	if len(places) > 0 {
		_ = w.writeDataToZip("places", places, zw)

		// 业务线：站群 TDK 模板挂在业务线上，缺了它演示分站的标题/关键词继承是空的。
		var businesses []model.GeoBusiness
		w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order(dialect.Q(w.DB, "`id` asc")).Limit(maxLimit).Find(&businesses)
		if len(businesses) > 0 {
			_ = w.writeDataToZip("geoBusinesses", businesses, zw)
		}

		// 区域只带引用子集：区域库是内置种子（3000+ 条），目标站点初始化时自带全量，
		// 全量写进演示包既撑体积，又会用种子覆盖用户对区域名/停用状态的改动。
		var allRegions []model.GeoRegion
		w.DB.Order(dialect.Q(w.DB, "`id` asc")).Find(&allRegions)
		regions := selectBackupGeoRegions(allRegions, places)
		if len(regions) > 0 {
			_ = w.writeDataToZip("geoRegions", regions, zw)
		}
	}
	// 定量发布任务只带配置：游标、发布计数、质检统计是运行时状态，
	// 灌进演示包会把源站进度带到目标站点。
	var publishTasks []model.PlacePublishTask
	w.DB.Order(dialect.Q(w.DB, "`id` asc")).Limit(maxLimit).Find(&publishTasks)
	if len(publishTasks) > 0 {
		configs := make([]backupPlacePublishTaskConfig, 0, len(publishTasks))
		for _, t := range publishTasks {
			configs = append(configs, backupPlacePublishTaskConfig{
				Id:          t.Id,
				Name:        t.Name,
				BizId:       t.BizId,
				PublishTime: t.PublishTime,
				DailyCount:  t.DailyCount,
				Status:      t.Status,
			})
		}
		_ = w.writeDataToZip("placePublishTasks", configs, zw)
	}
	return nil
}

// backupPlacePublishTaskConfig 是定量发布任务进演示包的最小配置视图。
// 刻意不嵌入 model.PlacePublishTask，避免运行时字段被 json.Marshal 带出去。
type backupPlacePublishTaskConfig struct {
	Id          uint   `json:"id"`
	Name        string `json:"name"`
	BizId       uint   `json:"biz_id"`
	PublishTime string `json:"publish_time"`
	DailyCount  uint   `json:"daily_count"`
	Status      uint   `json:"status"`
}

// selectBackupGeoRegions 挑出分站引用的区域及其完整父链。
//
// 带父链是因为 TDK 的省/市/区县变量来自 GetRegionPath，缺祖先会让演示分站
// 的标题继承断链；只带引用子集是因为区域库是内置种子（3000+ 条），目标站点
// 初始化时自带全量，全量写进演示包既撑体积又会覆盖用户对种子的改动。
// 深度上限 8 与 GetRegionPath 一致，兼作脏数据成环的护栏。
func selectBackupGeoRegions(all []model.GeoRegion, places []model.Place) []model.GeoRegion {
	byId := make(map[uint]*model.GeoRegion, len(all))
	for i := range all {
		byId[all[i].Id] = &all[i]
	}
	needed := make(map[uint]bool)
	for _, place := range places {
		current := place.RegionId
		for depth := 0; current != 0 && depth < 8; depth++ {
			if needed[current] {
				break
			}
			region, ok := byId[current]
			if !ok {
				break
			}
			needed[current] = true
			current = region.ParentId
		}
	}
	result := make([]model.GeoRegion, 0, len(needed))
	for _, region := range all {
		if needed[region.Id] {
			result = append(result, region)
		}
	}
	return result
}

func (w *Website) writeFileToZip(name string, filePath string, zw *zip.Writer) error {
	fullName := filePath
	file, err := os.Open(fullName)
	if err != nil {
		return err
	}
	defer file.Close()
	info, _ := file.Stat()
	header, err := zip.FileInfoHeader(info)
	header.Name = name
	header.Method = zip.Deflate
	if err != nil {
		return err
	}
	writer, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, _ = io.Copy(writer, file)
	_ = file.Close()

	return nil
}

func (w *Website) writeDataToZip(name string, data interface{}, zw *zip.Writer) error {
	buf, err := json.Marshal(data)
	if err != nil {
		return err
	}
	// 全局替换 域名
	buf = bytes.ReplaceAll(buf, []byte(w.System.BaseUrl), []byte{})
	if w.PluginStorage.StorageUrl != w.System.BaseUrl {
		buf = bytes.ReplaceAll(buf, []byte(w.PluginStorage.StorageUrl), []byte{})
	}
	size := len(buf)
	header := &zip.FileHeader{
		Name:               name,
		UncompressedSize64: uint64(size),
		Method:             zip.Deflate,
	}
	header.Modified = time.Now()
	header.SetMode(os.ModePerm)

	writer, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = writer.Write(buf)
	if err != nil {
		return err
	}

	return nil
}

func readAllFiles(dir string) []response.DesignFile {
	if !isDirExist(dir) {
		return []response.DesignFile{}
	}

	files, _ := os.ReadDir(dir)
	var fileList []response.DesignFile
	for _, file := range files {
		// .开头的，除了 .htaccess 其他都排除
		if strings.HasPrefix(file.Name(), ".") {
			continue
		}

		fullName := dir + "/" + file.Name()

		if file.IsDir() {
			fileList = append(fileList, readAllFiles(fullName)...)
		} else {
			info, err := file.Info()
			if err != nil {
				continue
			}
			fileList = append(fileList, response.DesignFile{
				Path:    fullName,
				LastMod: info.ModTime().Unix(),
				Size:    info.Size(),
			})
		}
	}

	return fileList
}

func isDirExist(dir string) bool {
	fi, err := os.Stat(dir)

	if err != nil {
		return os.IsExist(err)
	}

	return fi.IsDir()
}
