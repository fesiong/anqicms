package provider

// RegisterWebsiteForTest 将站点放入进程注册表并返回恢复函数，仅供跨包单元测试使用。
// 生产代码不要调用。
func RegisterWebsiteForTest(w *Website) (restore func()) {
	if w == nil {
		return func() {}
	}
	prev, had := websites.Get(w.Id)
	websites.Set(w)
	return func() {
		if had {
			websites.Set(prev)
		} else {
			websites.Delete(w.Id)
		}
	}
}
