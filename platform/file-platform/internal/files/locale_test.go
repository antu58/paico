package files

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFileErrorLanguage(t *testing.T) {
	for _, tc := range []struct{ deployment, header, want string }{
		{"", "", "zh-CN"}, {"en-US", "", "en-US"}, {"zh-CN", "en-US,zh;q=0.4", "en-US"}, {"en-US", "zh-Hans", "zh-CN"},
	} {
		t.Setenv("PAICO_DEFAULT_LOCALE", tc.deployment)
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Language", tc.header)
		w := httptest.NewRecorder()
		writeError(w, r, &Fault{Status: 401, Code: "invalid_issuer", Message: "身份不属于当前环境"})
		if w.Code != 401 || w.Header().Get("Content-Language") != tc.want || !strings.Contains(w.Body.String(), "invalid_issuer") || strings.Contains(w.Body.String(), "身份") != (tc.want == "zh-CN") {
			t.Error(tc)
		}
	}
}
