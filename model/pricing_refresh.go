package model

import "github.com/QuantumNous/new-api/common"

// RefreshPricing 强制立即重新计算与定价相关的缓存。
// 该方法用于需要最新数据的内部管理 API，
// 因此会绕过默认的 1 分钟延迟刷新。
func RefreshPricing() {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()

	modelVendorCache.db = nil
	if DB != nil {
		if err := updatePricing(); err != nil {
			common.SysError(err.Error())
		}
	}
}
