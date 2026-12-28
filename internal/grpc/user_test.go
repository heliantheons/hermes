package grpc

import (
	"testing"

	hermesv1 "github.com/heliantheons/hermes/internal/grpc/v1"
)

func TestBuildUserPatchUpdatesIncludesEmailVerified(t *testing.T) {
	t.Parallel()

	email := "alice@example.com"
	verified := true
	unverified := false

	t.Run("sets email and email_verified true", func(t *testing.T) {
		t.Parallel()
		got := buildUserPatchUpdates(&hermesv1.PatchUserRequest{
			Openid:        "user-1",
			Email:         &email,
			EmailVerified: &verified,
		})
		if got["email"] != email || got["email_verified"] != true || len(got) != 2 {
			t.Fatalf("buildUserPatchUpdates() = %#v, want email + email_verified=true", got)
		}
	})

	t.Run("preserves explicit email_verified false", func(t *testing.T) {
		t.Parallel()
		got := buildUserPatchUpdates(&hermesv1.PatchUserRequest{
			Openid:        "user-1",
			EmailVerified: &unverified,
		})
		if got["email_verified"] != false || len(got) != 1 {
			t.Fatalf("buildUserPatchUpdates() = %#v, want email_verified=false", got)
		}
	})

	t.Run("omits email_verified when nil", func(t *testing.T) {
		t.Parallel()
		got := buildUserPatchUpdates(&hermesv1.PatchUserRequest{
			Openid: "user-1",
			Email:  &email,
		})
		if _, exists := got["email_verified"]; exists {
			t.Fatalf("buildUserPatchUpdates() unexpectedly included email_verified: %#v", got)
		}
	})
}
