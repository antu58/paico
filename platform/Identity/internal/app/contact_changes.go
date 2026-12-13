package app

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

// A contact change is bound to one user, browser session, action and contact snapshot.
// Login/recent-authentication grants cannot substitute for its explicit first step.
type contactChangeRequest struct {
	Action              string `json:"action"`
	ContactType         string `json:"contact_type"`
	VerificationContact string `json:"verification_contact"`
	Identifier          string `json:"identifier"`
	VerificationCode    string `json:"verification_code"`
}

func contactSnapshot(u User) string {
	return fmt.Sprintf("%q:%t:%q:%t", u.Email, u.EmailVerified, u.Phone, u.PhoneVerified)
}
func usableContacts(u User) int {
	n := 0
	if u.Email != "" && u.EmailVerified {
		n++
	}
	if u.Phone != "" && u.PhoneVerified {
		n++
	}
	return n
}
func verifiedContact(u User, kind string) string {
	if kind == "email" && u.EmailVerified {
		return u.Email
	}
	if kind == "phone" && u.PhoneVerified {
		return u.Phone
	}
	return ""
}
func contactChangeError(w http.ResponseWriter, status int, code, detail string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": detail})
}

func (a *App) contactCodeAllowed(w http.ResponseWriter, r *http.Request, userID, identifier string) bool {
	if !a.allowRateLimit(w, "contact_change:user:"+rateLimitPart(userID), a.config.VerificationCodeRateLimit*2) ||
		!a.allowRateLimit(w, "contact_change:ip:"+rateLimitPart(a.requestIP(r)), a.config.VerificationCodeRateLimit*4) {
		return false
	}
	started, retry, err := a.store.StartVerificationCodeCooldown(identifier, a.config.VerificationCodeCooldown)
	if err != nil {
		contactChangeError(w, 503, "code_unavailable", "验证码服务暂时不可用")
		return false
	}
	if !started {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(retry.Seconds())+1)))
		contactChangeError(w, 429, "code_cooldown", "验证码发送过于频繁，请稍后重试")
		return false
	}
	return true
}

func (a *App) handleStartContactChange(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok {
		return
	}
	if token.SessionFamilyID == "" {
		contactChangeError(w, 403, "browser_session_required", "请使用浏览器登录后修改联系方式")
		return
	}
	var req contactChangeRequest
	if err := decodeJSONRequest(w, r, &req); err != nil {
		contactChangeError(w, 400, "invalid_request", err.Error())
		return
	}
	if (req.Action != "bind" && req.Action != "unbind") || (req.ContactType != "email" && req.ContactType != "phone") {
		contactChangeError(w, 400, "invalid_request", "请选择绑定或解绑，以及邮箱或手机号")
		return
	}
	verifyType := req.VerificationContact
	if req.Action == "unbind" {
		verifyType = req.ContactType
		if usableContacts(user) < 2 {
			contactChangeError(w, 409, "last_login_contact", "必须保留至少一个已验证的邮箱或手机号")
			return
		}
	}
	identifier := verifiedContact(user, verifyType)
	if identifier == "" {
		contactChangeError(w, 409, "verified_contact_required", "当前账号没有所选的已验证联系方式，请联系管理员协助恢复账号")
		return
	}
	if !a.contactCodeAllowed(w, r, user.ID, identifier) {
		return
	}
	id, code := randomToken(32), randomDigits(6)
	now := time.Now()
	// Expired proofs contain no usable grant; discard them on new requests.
	if _, err := a.store.db.ExecContext(r.Context(), `DELETE FROM contact_changes WHERE expires_at < now()`); err != nil {
		contactChangeError(w, 503, "change_unavailable", "暂时无法开始验证")
		return
	}
	_, err := a.store.db.ExecContext(r.Context(), `INSERT INTO contact_changes(id,user_id,family_id,action,contact_type,contact_snapshot,existing_identifier,stage,code_hash,code_expires_at,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,'existing',$8,$9,$10)`, id, user.ID, token.SessionFamilyID, req.Action, req.ContactType, contactSnapshot(user), identifier, verificationCodeHash(code, a.store.providerSecretEncryptionKey), now.Add(a.config.VerificationCodeTTL), now.Add(10*time.Minute))
	if err != nil {
		contactChangeError(w, 503, "change_unavailable", "暂时无法开始验证")
		return
	}
	if err := a.sendVerificationCode(identifier, code); err != nil {
		_, _ = a.store.db.ExecContext(r.Context(), `DELETE FROM contact_changes WHERE id=$1`, id)
		_ = a.store.ClearVerificationCodeCooldown(identifier)
		contactChangeError(w, 502, "delivery_failed", "验证码发送失败，请重试")
		return
	}
	writeJSON(w, 200, map[string]any{"id": id, "stage": "existing", "identifier": maskIdentifier(identifier), "expires_in": 600, "retry_after": int(a.config.VerificationCodeCooldown.Seconds())})
}

func (a *App) handleContactChange(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok {
		return
	}
	if token.SessionFamilyID == "" {
		contactChangeError(w, 403, "browser_session_required", "请使用浏览器登录")
		return
	}
	var req contactChangeRequest
	if err := decodeJSONRequest(w, r, &req); err != nil {
		contactChangeError(w, 400, "invalid_request", err.Error())
		return
	}
	if !a.allowRateLimit(w, "contact_change:verify:"+rateLimitPart(user.ID), a.config.LoginRateLimit*2) {
		return
	}
	tx, err := a.store.db.BeginTx(r.Context(), nil)
	if err != nil {
		contactChangeError(w, 503, "change_unavailable", "验证服务暂时不可用")
		return
	}
	defer tx.Rollback()
	// Lock the user before the proof: all changes serialize the last-contact invariant.
	user, err = scanUser(tx.QueryRowContext(r.Context(), `SELECT id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at FROM users WHERE id=$1 FOR UPDATE`, user.ID))
	if err != nil || user.Disabled {
		contactChangeError(w, 401, "unauthorized", "登录已失效，请重新登录")
		return
	}
	var action, kind, snapshot, existing, target, stage, hash string
	var attempts int
	var codeExpiry, expiry time.Time
	id := r.PathValue("change_id")
	err = tx.QueryRowContext(r.Context(), `SELECT action,contact_type,contact_snapshot,existing_identifier,target_identifier,stage,code_hash,attempts,code_expires_at,expires_at FROM contact_changes WHERE id=$1 AND user_id=$2 AND family_id=$3 FOR UPDATE`, id, user.ID, token.SessionFamilyID).Scan(&action, &kind, &snapshot, &existing, &target, &stage, &hash, &attempts, &codeExpiry, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		contactChangeError(w, 409, "change_expired", "验证流程已结束或不属于当前会话，请重新开始")
		return
	}
	if err != nil {
		contactChangeError(w, 503, "change_unavailable", "验证服务暂时不可用")
		return
	}
	if !expiry.After(time.Now()) || snapshot != contactSnapshot(user) {
		contactChangeError(w, 409, "change_expired", "联系方式已变化或验证已过期，请重新开始")
		return
	}
	step := r.PathValue("step")
	switch step {
	case "verify-existing", "confirm":
		expectedStage := "existing"
		if step == "confirm" {
			expectedStage = "target"
			if action == "unbind" {
				expectedStage = "verified"
			}
		}
		if stage != expectedStage {
			contactChangeError(w, 409, "verification_order", "请先完成当前验证步骤")
			return
		}
		if !(step == "confirm" && action == "unbind") {
			if attempts >= 5 || !codeExpiry.After(time.Now()) {
				contactChangeError(w, 409, "code_expired", "验证码已过期或尝试次数过多，请重新开始")
				return
			}
			got := verificationCodeHash(strings.TrimSpace(req.VerificationCode), a.store.providerSecretEncryptionKey)
			if len(req.VerificationCode) != 6 || subtle.ConstantTimeCompare([]byte(got), []byte(hash)) != 1 {
				if _, err := tx.ExecContext(r.Context(), `UPDATE contact_changes SET attempts=attempts+1 WHERE id=$1`, id); err != nil {
					contactChangeError(w, 503, "change_unavailable", "验证服务暂时不可用")
					return
				}
				if err := tx.Commit(); err != nil {
					contactChangeError(w, 503, "change_unavailable", "验证服务暂时不可用")
					return
				}
				contactChangeError(w, 400, "invalid_verification_code", "验证码不正确，请重新输入")
				return
			}
		}
		if step == "verify-existing" {
			_, err = tx.ExecContext(r.Context(), `UPDATE contact_changes SET stage='verified',code_hash='',attempts=0 WHERE id=$1`, id)
			if err == nil {
				err = tx.Commit()
			}
			if err != nil {
				contactChangeError(w, 503, "change_unavailable", "暂时无法保存验证结果")
				return
			}
			writeJSON(w, 200, map[string]string{"stage": "verified"})
			return
		}
		if action == "unbind" && (usableContacts(user) < 2 || verifiedContact(user, kind) != existing) {
			contactChangeError(w, 409, "last_login_contact", "必须保留至少一个已验证的邮箱或手机号")
			return
		}
		var row *sql.Row
		if action == "unbind" {
			if kind == "email" {
				row = tx.QueryRowContext(r.Context(), `UPDATE users SET email=NULL,email_verified=false WHERE id=$1 RETURNING id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at`, user.ID)
			} else {
				row = tx.QueryRowContext(r.Context(), `UPDATE users SET phone=NULL,phone_verified=false WHERE id=$1 RETURNING id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at`, user.ID)
			}
		} else {
			if kind == "email" {
				row = tx.QueryRowContext(r.Context(), `UPDATE users SET email=$2,email_verified=true WHERE id=$1 RETURNING id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at`, user.ID, target)
			} else {
				row = tx.QueryRowContext(r.Context(), `UPDATE users SET phone=$2,phone_verified=true WHERE id=$1 RETURNING id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at`, user.ID, target)
			}
		}
		updated, err := scanUser(row)
		var unique *pq.Error
		if errors.As(err, &unique) && unique.Code == "23505" {
			contactChangeError(w, 409, "identifier_in_use", "这个邮箱或手机号已被使用，原绑定保持不变")
			return
		}
		if err == nil {
			_, err = tx.ExecContext(r.Context(), `DELETE FROM contact_changes WHERE user_id=$1`, user.ID)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			contactChangeError(w, 503, "change_unavailable", "联系方式未能保存，请重试")
			return
		}
		writeJSON(w, 200, userToResponse(updated))
	case "target-code":
		if action != "bind" || (stage != "verified" && stage != "target") {
			contactChangeError(w, 409, "verification_order", "请先验证已有联系方式")
			return
		}
		identifier, normalizedKind, err := normalizeAndValidateIdentifier(req.Identifier)
		if err != nil || string(normalizedKind) != kind {
			contactChangeError(w, 400, "invalid_identifier", contactIdentifierError(kind))
			return
		}
		if identifier == verifiedContact(user, kind) {
			contactChangeError(w, 409, "already_bound", "这个联系方式已经绑定")
			return
		}
		if !a.contactCodeAllowed(w, r, user.ID, identifier) {
			return
		}
		code := randomDigits(6)
		_, err = tx.ExecContext(r.Context(), `UPDATE contact_changes SET stage='target',target_identifier=$2,code_hash=$3,attempts=0,code_expires_at=$4 WHERE id=$1`, id, identifier, verificationCodeHash(code, a.store.providerSecretEncryptionKey), time.Now().Add(a.config.VerificationCodeTTL))
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			contactChangeError(w, 503, "change_unavailable", "暂时无法保存验证码")
			return
		}
		if err := a.sendVerificationCode(identifier, code); err != nil {
			// Only clear this code, never invalidate a concurrently issued replacement.
			_, _ = a.store.db.ExecContext(r.Context(), `UPDATE contact_changes SET stage='verified',code_hash='' WHERE id=$1 AND code_hash=$2`, id, verificationCodeHash(code, a.store.providerSecretEncryptionKey))
			_ = a.store.ClearVerificationCodeCooldown(identifier)
			contactChangeError(w, 502, "delivery_failed", "验证码发送失败，请重试")
			return
		}
		writeJSON(w, 200, map[string]any{"stage": "target", "identifier": maskIdentifier(identifier), "retry_after": int(a.config.VerificationCodeCooldown.Seconds())})
	default:
		contactChangeError(w, 404, "unknown_step", "验证步骤不存在")
	}
}

// Old clients must upgrade instead of bypassing the existing-contact proof.
func (a *App) handleLegacyContactChange(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := a.requireUserAccess(w, r, scopeAccountWrite); !ok {
		return
	}
	contactChangeError(w, 409, "contact_change_required", "请使用分步联系方式验证接口 /api/me/contact-changes")
}
