package hermes

import (
	"errors"
	"slices"
	"testing"
)

func TestValidateChannelTypes(t *testing.T) {
	t.Parallel()

	t.Run("accepts valid channel_type enum values", func(t *testing.T) {
		t.Parallel()
		got, err := validateChannelTypes([]string{" email-code ", "totp", "webauthn", "wxmp"})
		if err != nil {
			t.Fatalf("validateChannelTypes() error = %v", err)
		}
		want := []string{"email-code", "totp", "webauthn", "wxmp"}
		if !slices.Equal(got, want) {
			t.Fatalf("got = %v, want %v", got, want)
		}
	})

	for _, tc := range []struct {
		name  string
		input []string
	}{
		{name: "empty list", input: nil},
		{name: "unknown channel_type", input: []string{"email-code", "carrier-pigeon"}},
		{name: "captcha is not a standalone channel_type", input: []string{"captcha"}},
		{name: "duplicate channel_type", input: []string{"email-code", " email-code "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := validateChannelTypes(tc.input); !errors.Is(err, ErrInvalidChallengeSetting) {
				t.Fatalf("validateChannelTypes(%v) err = %v, want ErrInvalidChallengeSetting", tc.input, err)
			}
		})
	}
}
