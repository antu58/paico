package app

import (
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
)

type identifierKind string

const (
	identifierEmail identifierKind = "email"
	identifierPhone identifierKind = "phone"
)

var (
	errInvalidIdentifier = errors.New("identifier must be a valid email address or phone number")

	emailLocalRE  = regexp.MustCompile("^[a-z0-9.!#$%&'*+/=?^_`{|}~-]+$")
	domainLabelRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	e164PhoneRE   = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)
	cnPhoneRE     = regexp.MustCompile(`^1[3-9][0-9]{9}$`)
)

func normalizeAndValidateIdentifier(identifier string) (string, identifierKind, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return "", "", errors.New("identifier is required")
	}

	if strings.Contains(identifier, "@") {
		email, ok := normalizeEmailIdentifier(identifier)
		if !ok {
			return "", "", errInvalidIdentifier
		}
		return email, identifierEmail, nil
	}

	phone, ok := normalizePhoneIdentifier(identifier)
	if !ok {
		return "", "", errInvalidIdentifier
	}
	return phone, identifierPhone, nil
}

func normalizeIdentifier(identifier string) string {
	normalized, _, err := normalizeAndValidateIdentifier(identifier)
	if err == nil {
		return normalized
	}
	return strings.ToLower(strings.TrimSpace(identifier))
}

func normalizeEmailIdentifier(identifier string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(identifier))
	if len(email) < 3 || len(email) > 254 || hasSpaceOrControl(email) {
		return "", false
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || address.Name != "" {
		return "", false
	}

	parts := strings.Split(email, "@")
	if len(parts) != 2 {
		return "", false
	}
	local, domain := parts[0], parts[1]
	if len(local) == 0 || len(local) > 64 || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "", false
	}
	if !emailLocalRE.MatchString(local) {
		return "", false
	}
	if !validEmailDomain(domain) {
		return "", false
	}
	return email, true
}

func validEmailDomain(domain string) bool {
	if len(domain) == 0 || len(domain) > 253 || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !domainLabelRE.MatchString(label) {
			return false
		}
	}
	tld := labels[len(labels)-1]
	return len(tld) >= 2 && hasASCIILetter(tld)
}

func normalizePhoneIdentifier(identifier string) (string, bool) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return "", false
	}
	var builder strings.Builder
	for _, r := range identifier {
		switch {
		case r >= '0' && r <= '9':
			builder.WriteRune(r)
		case r == '+' && builder.Len() == 0:
			builder.WriteRune(r)
		case r == ' ' || r == '-' || r == '(' || r == ')':
			continue
		default:
			return "", false
		}
	}
	phone := builder.String()
	if strings.HasPrefix(phone, "+86") {
		nationalPhone := strings.TrimPrefix(phone, "+86")
		if cnPhoneRE.MatchString(nationalPhone) {
			return nationalPhone, true
		}
	}
	if e164PhoneRE.MatchString(phone) || cnPhoneRE.MatchString(phone) {
		return phone, true
	}
	return "", false
}

func hasSpaceOrControl(value string) bool {
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasASCIILetter(value string) bool {
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return true
		}
	}
	return false
}
