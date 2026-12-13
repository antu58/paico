package app

import "testing"

func TestNormalizeAndValidateIdentifier(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		identifier string
		want       string
		wantKind   identifierKind
		wantErr    bool
	}{
		{
			name:       "email lowercased",
			identifier: " Alice+Test@Example.COM ",
			want:       "alice+test@example.com",
			wantKind:   identifierEmail,
		},
		{
			name:       "test email",
			identifier: testUserEmail,
			want:       testUserEmail,
			wantKind:   identifierEmail,
		},
		{
			name:       "mainland china phone",
			identifier: "13800138000",
			want:       "13800138000",
			wantKind:   identifierPhone,
		},
		{
			name:       "mainland china e164 phone",
			identifier: "+8613800138000",
			want:       "13800138000",
			wantKind:   identifierPhone,
		},
		{
			name:       "e164 phone with separators",
			identifier: "+1 (415) 555-2671",
			want:       "+14155552671",
			wantKind:   identifierPhone,
		},
		{
			name:       "missing domain dot",
			identifier: "alice@localhost",
			wantErr:    true,
		},
		{
			name:       "consecutive local dots",
			identifier: "alice..ops@example.com",
			wantErr:    true,
		},
		{
			name:       "invalid domain label",
			identifier: "alice@-example.com",
			wantErr:    true,
		},
		{
			name:       "short phone",
			identifier: "12345",
			wantErr:    true,
		},
		{
			name:       "phone with letters",
			identifier: "1380013800a",
			wantErr:    true,
		},
		{
			name:       "plain username",
			identifier: "alice",
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotKind, err := normalizeAndValidateIdentifier(tt.identifier)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("normalizeAndValidateIdentifier(%q) error = nil, want error", tt.identifier)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeAndValidateIdentifier(%q) error = %v", tt.identifier, err)
			}
			if got != tt.want || gotKind != tt.wantKind {
				t.Fatalf("normalizeAndValidateIdentifier(%q) = %q/%s, want %q/%s", tt.identifier, got, gotKind, tt.want, tt.wantKind)
			}
		})
	}
}
