package app

import (
	"errors"
	"strings"
)

const appReviewLoginPurpose = "app-review-login"
const appReviewLoginACR = "urn:identity:acr:app-review"

func (c Config) validateAppReviewLogin() error {
	if c.AppReviewUserID == "" && c.AppReviewClientID == "" && c.AppReviewCode == "" {
		return nil
	}
	if c.AppReviewUserID == "" || c.AppReviewClientID == "" || c.AppReviewCode == "" {
		return errors.New("IDENTITY_APP_REVIEW_USER_ID, IDENTITY_APP_REVIEW_CLIENT_ID and IDENTITY_APP_REVIEW_CODE must be configured together")
	}
	if !c.SelfLoginEnabled {
		return errors.New("app review login requires IDENTITY_SELF_LOGIN_ENABLED=true")
	}
	if len(c.AppReviewCode) != 6 || strings.IndexFunc(c.AppReviewCode, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return errors.New("IDENTITY_APP_REVIEW_CODE must contain exactly six ASCII digits")
	}
	return nil
}

func (c Config) isAppReviewLogin(clientID string, user User) bool {
	return c.AppReviewUserID != "" && c.AppReviewUserID == user.ID && c.AppReviewClientID == clientID
}
