package response

import "kandaoni.com/anqicms/config"

type BackupInfo struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	LastMod  int64  `json:"last_mod"`
	Remark   string `json:"remark"`
	Trigger  string `json:"trigger"`  // manual|schedule|""（旧备份为空）
	Location string `json:"location"` // local|oss|both：本地、仅远端、双份
}

type BackupScheduleStatus struct {
	Config        *config.PluginBackupScheduleConfig `json:"config"`
	FreeSpace     int64                              `json:"free_space"`     // 备份目录所在文件系统可用字节
	EstimatedSize int64                              `json:"estimated_size"` // 下次备份预计占用字节
	MinFreeBytes  int64                              `json:"min_free_bytes"` // 最低保留空闲字节（1GB）
	CanBackup     bool                               `json:"can_backup"`     // 空间是否足够执行备份
	SpaceMessage  string                             `json:"space_message"`  // 空间不足时的原因说明
	Timezone      string                             `json:"timezone"`       // 计划执行时使用的时区
}
