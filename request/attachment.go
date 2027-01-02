package request

type Attachment struct {
	Id           uint   `json:"id"`            // 附件 ID
	FileName     string `json:"file_name"`     // 附件名称（即附件 ALT）
	Alt          string `json:"alt"`           // 附件 ALT 文本（与 file_name 同义，file_name 为空时生效）
	FileLocation string `json:"file_location"` // 附件存储位置
}

type AttachmentDeleteRequest struct {
	Id uint `json:"id"` // 附件 ID
}

type ChangeAttachmentCategory struct {
	CategoryId uint   `json:"category_id"` // 分类 ID
	Ids        []uint `json:"ids"`         // 附件 ID
}

type AttachmentAddRemoteUrl struct {
	CategoryId uint     `json:"category_id"` // 分类 ID
	FolderId   uint     `json:"folder_id"`   // 文件夹 ID
	Urls       []string `json:"urls"`        // 附件 URL
}

type AttachmentFolderRequest struct {
	Id    uint   `json:"id"`
	Title string `json:"title"`
}

type ChangeAttachmentFolder struct {
	FolderId uint   `json:"folder_id"`
	Ids      []uint `json:"ids"`
}
