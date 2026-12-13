package app

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"sort"
	"strings"
	"time"
)

type aliyunSMSResponse struct {
	Code      string `json:"Code"`
	Message   string `json:"Message"`
	RequestID string `json:"RequestId"`
	BizID     string `json:"BizId"`
}

func (a *App) sendVerificationCode(identifier, code string) error {
	identifier, kind, err := normalizeAndValidateIdentifier(identifier)
	if err != nil {
		return err
	}
	if kind == identifierEmail {
		if !a.smtpConfigured() {
			return errors.New("smtp configuration is required for email verification codes")
		}
		return a.sendEmailCode(identifier, code)
	}
	if !a.smsConfigured() {
		return errors.New("sms configuration is required for phone verification codes")
	}
	if err := a.sendAliyunSMS(identifier, code); err != nil {
		log.Printf("sms verification code delivery failed: %v", err)
		return err
	}
	return nil
}

func (a *App) smsConfigured() bool {
	return a.config.smsConfigured()
}

func (a *App) smtpConfigured() bool {
	return a.config.smtpConfigured()
}

func (a *App) sendEmailCode(email, code string) error {
	addr := a.config.SMTPHost + ":" + a.config.SMTPPort
	var auth smtp.Auth
	if a.config.SMTPUsername != "" || a.config.SMTPPassword != "" {
		auth = smtp.PlainAuth("", a.config.SMTPUsername, a.config.SMTPPassword, a.config.SMTPHost)
	}
	fromAddress, err := smtpEnvelopeAddress(a.config.SMTPFrom)
	if err != nil {
		return err
	}
	message := verificationEmailMessage(a.config.SMTPFrom, email, a.config.ProjectName, code, a.config.VerificationCodeTTL)
	switch strings.TrimSpace(a.config.SMTPPort) {
	case "465":
		return sendMailOverTLS(addr, a.config.SMTPHost, auth, fromAddress, []string{email}, []byte(message))
	case "587":
		return sendMailWithSTARTTLS(addr, a.config.SMTPHost, auth, fromAddress, []string{email}, []byte(message))
	default:
		if a.config.isProduction() {
			return errors.New("SMTP_PORT must be 465 or 587 in production")
		}
		return smtp.SendMail(addr, auth, fromAddress, []string{email}, []byte(message))
	}
}

func verificationEmailMessage(from, to, projectName, code string, validity time.Duration) string {
	validMinutes := int((validity + time.Minute - 1) / time.Minute)
	if validMinutes < 1 {
		validMinutes = 1
	}
	brand := strings.TrimSpace(projectName)
	subject := mime.QEncoding.Encode("UTF-8", fmt.Sprintf("【%s】验证码", brand))
	return strings.Join([]string{
		"From: " + from,
		"To: " + to,
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: 8bit",
		"",
		fmt.Sprintf("【%s】您的验证码为：%s。", brand, code),
		"",
		fmt.Sprintf("验证码在 %d 分钟内有效，请勿向他人透露。", validMinutes),
		"如非本人操作，请忽略此邮件。",
	}, "\r\n")
}

func smtpEnvelopeAddress(value string) (string, error) {
	address, err := mail.ParseAddress(value)
	if err != nil {
		return "", err
	}
	return address.Address, nil
}

func sendMailOverTLS(addr, host string, auth smtp.Auth, from string, to []string, message []byte) error {
	conn, err := tls.Dial("tcp", addr, &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: host,
	})
	if err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()

	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	for _, recipient := range to {
		if err := client.Rcpt(recipient); err != nil {
			return err
		}
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := writer.Write(message); err != nil {
		_ = writer.Close()
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return client.Quit()
}

func sendMailWithSTARTTLS(addr, host string, auth smtp.Auth, from string, to []string, message []byte) error {
	client, err := smtp.Dial(addr)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := client.Hello("localhost"); err != nil {
		return err
	}
	if ok, _ := client.Extension("STARTTLS"); !ok {
		return errors.New("smtp server does not support STARTTLS")
	}
	config := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: host,
	}
	if err := client.StartTLS(config); err != nil {
		return err
	}
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	for _, recipient := range to {
		if err := client.Rcpt(recipient); err != nil {
			return err
		}
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := writer.Write(message); err != nil {
		_ = writer.Close()
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return client.Quit()
}

func (a *App) sendAliyunSMS(phone, code string) error {
	params := map[string]string{
		"AccessKeyId":      a.config.SMSAccessKeyID,
		"Action":           "SendSms",
		"Format":           "JSON",
		"PhoneNumbers":     phone,
		"RegionId":         a.config.SMSRegionID,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureNonce":   randomHex(16),
		"SignatureVersion": "1.0",
		"SignName":         a.config.SMSSignName,
		"TemplateCode":     a.config.SMSTemplateCode,
		"TemplateParam":    fmt.Sprintf(`{"code":"%s"}`, code),
		"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"Version":          "2017-05-25",
	}
	params["Signature"] = aliyunSignature("POST", params, a.config.SMSAccessKeySecret)

	endpoint, err := aliyunSMSEndpoint(a.config.SMSEndpoint, a.config.isProduction())
	if err != nil {
		return err
	}

	requestBody := url.Values{}
	for key, value := range params {
		requestBody.Set(key, value)
	}
	request, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(requestBody.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	var payload aliyunSMSResponse
	if err := doExternalJSON(a.httpClient, request, &payload, externalRequestOptions{
		EndpointName: "aliyun sms endpoint",
	}); err != nil {
		return err
	}
	if payload.Code != "OK" {
		if payload.Message == "" {
			payload.Message = payload.Code
		}
		return fmt.Errorf("aliyun sms send failed: code=%s message=%s request_id=%s", payload.Code, payload.Message, payload.RequestID)
	}
	return nil
}

func aliyunSMSEndpoint(raw string, requireHTTPS bool) (string, error) {
	endpoint := strings.TrimSpace(raw)
	if endpoint == "" {
		endpoint = "dysmsapi.aliyuncs.com"
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("SMS_ENDPOINT must be an absolute URL")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", errors.New("SMS_ENDPOINT scheme must be http or https")
	}
	if requireHTTPS && parsed.Scheme != "https" {
		return "", errors.New("SMS_ENDPOINT must use https in production")
	}
	return parsed.String(), nil
}

func aliyunSignature(method string, params map[string]string, secret string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, aliyunPercentEncode(key)+"="+aliyunPercentEncode(params[key]))
	}
	canonicalizedQuery := strings.Join(parts, "&")
	stringToSign := method + "&%2F&" + aliyunPercentEncode(canonicalizedQuery)

	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func aliyunPercentEncode(value string) string {
	encoded := url.QueryEscape(value)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	encoded = strings.ReplaceAll(encoded, "%7E", "~")
	return encoded
}

func randomHex(size int) string {
	bytes := make([]byte, size)
	if _, err := rand.Read(bytes); err != nil {
		panic(err)
	}
	return hex.EncodeToString(bytes)
}
