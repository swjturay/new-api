package setting

import (
	"errors"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

var DefaultUserMaxConcurrency atomic.Int64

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
