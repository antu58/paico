package files

import (
	"net/http"
	"os"
	"strings"

	"golang.org/x/text/language"
)

// The file service has no access to Core profiles. Clients send their effective
// language; calls without a preference inherit the deployment setting.
func fileErrorCopy(r *http.Request, fault Fault) (string, string) {
	tag := os.Getenv("PAICO_DEFAULT_LOCALE")
	tags, _, _ := language.ParseAcceptLanguage(strings.Join(r.Header.Values("Accept-Language"), ","))
	for _, candidate := range tags {
		if candidate != language.Und {
			tag = candidate.String()
			break
		}
	}
	base, _, _ := strings.Cut(tag, "-")
	chinese := tag == "" || strings.EqualFold(base, "zh")
	lang := "en-US"
	if chinese {
		lang = "zh-CN"
	}
	if copy, ok := fileErrors[fault.Code]; ok {
		if chinese {
			return lang, copy.zh
		}
		return lang, copy.en
	}
	if chinese {
		switch fault.Status {
		case 401:
			return lang, "身份无效或已过期，请重新登录"
		case 403:
			return lang, "无权执行此文件操作"
		case 404:
			return lang, "文件或上传记录不存在"
		case 409:
			return lang, "文件状态已变化，请刷新后重试"
		case 413:
			return lang, "文件或请求过大"
		case 429:
			return lang, "请求过于频繁，请稍后重试"
		}
		if fault.Status >= 500 {
			return lang, "文件服务暂不可用，请稍后重试"
		}
		return lang, "文件请求无效，请检查后重试"
	}
	return lang, fault.Message
}

var fileErrors = map[string]struct{ zh, en string }{
	"invalid_issuer":            {"身份不属于当前环境", "This identity belongs to another environment."},
	"invalid_service_identity":  {"服务身份无效或已过期", "The service identity is invalid or expired."},
	"authorization_unavailable": {"权限验证暂时不可用", "Authorization is temporarily unavailable."},
	"permission_denied":         {"暂无文件操作权限", "Permission to manage files is required."},
	"user_required":             {"个人上传需要用户身份", "Sign in before uploading personal files."},
	"producer_mismatch":         {"仅上传主体可完成批次", "Only the uploader can complete this batch."},
}
