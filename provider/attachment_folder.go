package provider

import (
	"errors"
	"kandaoni.com/anqicms/library/dialect"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

func (w *Website) GetAttachmentFolders() ([]*model.AttachmentFolder, error) {
	var folders []*model.AttachmentFolder
	err := w.DB.Model(&model.AttachmentFolder{}).Where(dialect.Q(w.DB, "`status` = 1")).Order("id desc").Find(&folders).Error
	return folders, err
}

func (w *Website) SaveAttachmentFolder(req *request.AttachmentFolderRequest) (*model.AttachmentFolder, error) {
	if req.Title == "" {
		return nil, errors.New(w.Tr("NameCannotBeEmpty"))
	}
	var folder model.AttachmentFolder
	if req.Id > 0 {
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.Id).Take(&folder).Error; err != nil {
			return nil, err
		}
	}
	folder.Title = req.Title
	folder.Status = 1
	if err := w.DB.Save(&folder).Error; err != nil {
		return nil, err
	}
	return &folder, nil
}

func (w *Website) DeleteAttachmentFolder(id uint) error {
	if id == 0 {
		return nil
	}
	// 删除文件夹不删除图片，只把图片移出该文件夹，避免误删资源。
	w.DB.Model(&model.Attachment{}).Where(dialect.Q(w.DB, "`folder_id` = ?"), id).UpdateColumn("folder_id", 0)
	return w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).Delete(&model.AttachmentFolder{}).Error
}

func (w *Website) ChangeAttachmentFolder(folderId uint, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return w.DB.Model(&model.Attachment{}).Where(dialect.Q(w.DB, "`id` IN(?)"), ids).UpdateColumn("folder_id", folderId).Error
}
