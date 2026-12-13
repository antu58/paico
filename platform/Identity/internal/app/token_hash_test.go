package app

import "testing"

func TestVerificationCodeHashUsesServerSecret(t *testing.T) {
	const code = "123456"
	left := verificationCodeHash(code, "verification-code-secret-one")
	right := verificationCodeHash(code, "verification-code-secret-two")
	if left == tokenHash(code) {
		t.Fatal("verification code hash must not be an unkeyed token hash")
	}
	if left == right {
		t.Fatal("verification code hash must change when the server secret changes")
	}
	if !verificationCodeHashEqual(left, verificationCodeHash(" 123456 ", "verification-code-secret-one")) {
		t.Fatal("verification code hash must normalize surrounding whitespace")
	}
}
