// Package region defines the locale and time-zone contract shared by Core and push.
package region

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"golang.org/x/text/language"
)

const (
	Chinese  = "zh-CN"
	English  = "en-US"
	Shanghai = "Asia/Shanghai"
)

func Locale(value string) (string, bool) {
	if value == "" || len(value) > 64 || strings.Contains(value, "_") {
		return "", false
	}
	tag, err := language.Parse(value)
	base, _, _ := tag.Raw()
	if err != nil || base.String() == "und" {
		return "", false
	}
	return tag.String(), true
}

func Zone(value string) (*time.Location, bool) {
	if value == "" || value == "Local" || len(value) > 128 || strings.ContainsAny(value, "\\:\x00") || strings.HasPrefix(value, "posix/") || strings.HasPrefix(value, "right/") || value == "localtime" || value == "posixrules" {
		return nil, false
	}
	loc, err := time.LoadLocation(value)
	return loc, err == nil
}

func Validate() error {
	if s := os.Getenv("PAICO_DEFAULT_LOCALE"); s != "" {
		if _, ok := Locale(s); !ok {
			return errors.New("invalid PAICO_DEFAULT_LOCALE: expected a BCP 47 language tag")
		}
	}
	if s := os.Getenv("PAICO_DEFAULT_TIMEZONE"); s != "" {
		if _, ok := Zone(s); !ok {
			return errors.New("invalid PAICO_DEFAULT_TIMEZONE: expected an IANA time zone")
		}
	}
	return nil
}

func DefaultLocale() string {
	if s, ok := Locale(os.Getenv("PAICO_DEFAULT_LOCALE")); ok {
		return s
	}
	return Chinese
}

func DefaultZone() *time.Location {
	for _, key := range []string{"PAICO_DEFAULT_TIMEZONE", "MEMORY_UPKEEP_TIMEZONE"} {
		if loc, ok := Zone(os.Getenv(key)); ok {
			return loc
		}
	}
	loc, _ := Zone(Shanghai)
	return loc
}

// Language returns the actual translation, not a guessed country or time zone.
func Language(preferred string) string {
	if preferred == "" {
		preferred = DefaultLocale()
	}
	base, _, _ := strings.Cut(preferred, "-")
	if strings.EqualFold(base, "zh") {
		return Chinese
	}
	return English
}

// RFC 9110 §12.5.4 uses RFC 4647 basic language ranges and the qvalue
// grammar from §12.4.2. A wildcard expresses no particular language choice.
var weightedLanguage = regexp.MustCompile(`^([A-Za-z]{1,8})(?:-[A-Za-z0-9]{1,8})*(?:[ \t]*;[ \t]*[qQ]=(0(?:\.[0-9]{0,3})?|1(?:\.0{0,3})?))?$`)

func Negotiate(fields []string, preferred string) string {
	selected, best := Language(preferred), 0.0
	excluded := false
	for _, field := range fields {
		for _, value := range strings.Split(field, ",") {
			m := weightedLanguage.FindStringSubmatch(strings.Trim(value, " \t"))
			if m == nil {
				continue
			}
			weight := 1.0
			if m[2] != "" {
				weight, _ = strconv.ParseFloat(m[2], 64)
			}
			if weight == 0 && Language(m[1]) == selected {
				excluded = true
			}
			if weight > best { // stable header order on ties; never select q=0
				best, selected = weight, Language(m[1])
			}
		}
	}
	if best == 0 && excluded {
		if selected == Chinese {
			return English
		}
		return Chinese
	}
	return selected
}
