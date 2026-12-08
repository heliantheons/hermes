package grpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func TestWriteUserLookupError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
		want codes.Code
	}{
		{"missing record", gorm.ErrRecordNotFound, codes.NotFound},
		{"database failure", errors.New("connection failed"), codes.Internal},
		{"deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
		{"cancellation", context.Canceled, codes.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := writeUserLookupError(t.Context(), nil, fmt.Errorf("private DB detail: %w", tc.err))
			if status.Code(got) != tc.want || strings.Contains(got.Error(), "private DB detail") {
				t.Fatalf("lookup RPC error = %v, want %s without DB details", got, tc.want)
			}
		})
	}
}
