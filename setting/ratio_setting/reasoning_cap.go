package ratio_setting

import "slices"

var reasoningLevels = [...]string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

func ReasoningEffortRank(effort string) int {
	if effort == "disabled" {
		effort = "persistent"
	}
	return slices.Index(reasoningLevels[:], effort)
}

// StricterReasoningCap combines optional limits. An unknown level sets no limit.
func StricterReasoningCap(first, second string) string {
	a, b := ReasoningEffortRank(first), ReasoningEffortRank(second)
	if b >= 0 && (a < 0 || b < a) {
		return second
	}
	if a >= 0 {
		return first
	}
	return ""
}

func GroupReasoningCap(group string) string {
	caps := GetGroupRatioSetting().GroupMaxReasoningEffort
	if caps == nil {
		return ""
	}
	cap, _ := caps.Get(group)
	return cap
}
