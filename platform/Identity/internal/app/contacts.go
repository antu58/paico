package app

import "strings"

func contactIdentifierError(contactType string) string {
	if strings.EqualFold(strings.TrimSpace(contactType), string(identifierPhone)) {
		return "phone must be a valid phone number"
	}
	return "email must be a valid email address"
}

func contactVerified(user User, kind identifierKind) bool {
	if kind == identifierEmail {
		return user.EmailVerified
	}
	return user.PhoneVerified
}
