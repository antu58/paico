package protocol

import "strings"

func (v PaiSetupOutput) Valid() bool {
	for _, s := range []string{v.Soul, v.DescriptionZH, v.DescriptionEN} {
		if strings.TrimSpace(s) == "" || strings.ContainsRune(s, 0) {
			return false
		}
	}
	return len(v.Soul) <= 8192 && len([]rune(v.DescriptionZH)) <= 120 && len([]rune(v.DescriptionEN)) <= 120 && len(v.Skills)+len(v.Recommended)+len(v.MCP) <= 16
}
