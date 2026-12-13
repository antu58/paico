package app

import (
	"io"
	"mime"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestVerificationEmailUsesChineseSubjectAndBody(t *testing.T) {
	raw := verificationEmailMessage("森林防火 <no-reply@example.com>", "user@example.com", "森林防火", "335909", 10*time.Minute)
	message, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("parse verification email: %v", err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("decode verification email subject: %v", err)
	}
	if subject != "【森林防火】验证码" {
		t.Fatalf("subject = %q, want Chinese subject", subject)
	}
	body, err := io.ReadAll(message.Body)
	if err != nil {
		t.Fatalf("read verification email body: %v", err)
	}
	text := string(body)
	for _, expected := range []string{"【森林防火】您的验证码为：335909。", "验证码在 10 分钟内有效，请勿向他人透露。", "如非本人操作，请忽略此邮件。"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("verification email body is missing %q: %q", expected, text)
		}
	}
	for _, unexpected := range []string{"verification code", "Your "} {
		if strings.Contains(text, unexpected) {
			t.Fatalf("verification email body contains mixed-language text %q: %q", unexpected, text)
		}
	}
}
