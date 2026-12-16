package region

import "testing"

func TestConfig(t *testing.T) {
	t.Setenv("PAICO_DEFAULT_LOCALE", "")
	t.Setenv("PAICO_DEFAULT_TIMEZONE", "")
	t.Setenv("MEMORY_UPKEEP_TIMEZONE", "")
	if DefaultLocale() != Chinese || DefaultZone().String() != Shanghai {
		t.Fatal("missing defaults")
	}
	t.Setenv("MEMORY_UPKEEP_TIMEZONE", "Europe/London")
	if DefaultZone().String() != "Europe/London" {
		t.Fatal("legacy timezone")
	}
	t.Setenv("PAICO_DEFAULT_LOCALE", "en-us")
	t.Setenv("PAICO_DEFAULT_TIMEZONE", "America/Los_Angeles")
	if Validate() != nil || DefaultLocale() != English || DefaultZone().String() != "America/Los_Angeles" {
		t.Fatal("US defaults")
	}
	if Negotiate([]string{"*"}, "zh-Hans") != Chinese || Negotiate([]string{"zh;q=0.3,en-GB;q=0.9"}, "zh-CN") != English || Negotiate([]string{"en;q=0"}, "") != Chinese {
		t.Fatal("language precedence")
	}
	for _, value := range []string{"Local", "../etc", "PST8/X", "UTC+8", "-0700", "posix/Asia/Shanghai", "Mars/Base"} {
		t.Setenv("PAICO_DEFAULT_TIMEZONE", value)
		if Validate() == nil {
			t.Errorf("accepted %s", value)
		}
	}
	t.Setenv("PAICO_DEFAULT_TIMEZONE", "UTC")
	for _, value := range []string{"zh_CN", "not a locale", "en;q=0", "und", "-", "*"} {
		t.Setenv("PAICO_DEFAULT_LOCALE", value)
		if Validate() == nil {
			t.Errorf("accepted %s", value)
		}
	}
}
