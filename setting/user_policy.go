package setting

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

const (
	MaxUserConcurrencyQueueTimeoutSeconds = 300
	MaxUserConcurrencyMaxQueueSize        = 100
)

var (
	DefaultUserMaxConcurrency          atomic.Int64
	UserConcurrencyQueueTimeoutSeconds atomic.Int64
	UserConcurrencyMaxQueueSize        atomic.Int64
)

const RegisterSubscriptionPlansOption = "DefaultRegisterSubscriptionPlanIDs"

var registerSubscriptionPlans atomic.Pointer[[]int]

func SetDefaultRegisterSubscriptionPlanIDs(ids []int) {
	snapshot := slices.Clone(ids)
	registerSubscriptionPlans.Store(&snapshot)
}

func GetDefaultRegisterSubscriptionPlanIDs() []int {
	if ids := registerSubscriptionPlans.Load(); ids != nil {
		return slices.Clone(*ids)
	}
	return nil
}

func NormalizeRegisterSubscriptionPlanIDs(raw string) ([]int, string, error) {
	var ids []int
	if err := common.UnmarshalJsonStr(raw, &ids); err != nil || ids == nil || slices.ContainsFunc(ids, func(id int) bool { return id <= 0 || int64(id) > 9007199254740991 }) {
		return nil, "", common.NewMessage("Subscription plan IDs must be a JSON array of positive integers")
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	data, err := common.Marshal(ids)
	return ids, string(data), err
}

const DefaultDepartmentOptions = `["上海海思研发项目办公室","智慧媒体开发部","智慧家庭开发部","短距穿戴开发部","移动终端与MCU开发部","芯片开发二部","解决方案开发与验证部","长距开发部","信源技术开发部","贝叶斯实验室","架构设计与技术规划部","鼎桥","研发质量与运营部"]`

func NormalizeDepartmentOptions(value string) (string, error) {
	var names []string
	if err := common.UnmarshalJsonStr(value, &names); err != nil || names == nil {
		return "", errors.New("invalid department options")
	}
	seen := map[string]bool{}
	normalized := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || utf8.RuneCountInString(name) > 128 {
			return "", errors.New("invalid department name")
		}
		if !seen[name] {
			seen[name] = true
			normalized = append(normalized, name)
		}
	}
	data, err := common.Marshal(normalized)
	return string(data), err
}
