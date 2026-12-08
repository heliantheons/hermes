package grpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"github.com/heliantheons/common/errs"
)

func TestGRPCErrorClassificationAndRedaction(t *testing.T) {
	t.Parallel()
	interceptor := errs.UnaryServerInterceptor(nil)
	info := &grpc.UnaryServerInfo{FullMethod: "/hermes.v1.UserService/GetDecryptedUser"}

	for _, tc := range []struct {
		name string
		err  error
		want codes.Code
	}{
		{"missing record", gorm.ErrRecordNotFound, codes.NotFound},
		{"duplicate key", gorm.ErrDuplicatedKey, codes.AlreadyExists},
		{"database failure", errors.New("connection failed"), codes.Internal},
		{"deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
		{"cancellation", context.Canceled, codes.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, got := interceptor(t.Context(), nil, info, func(context.Context, any) (any, error) {
				return nil, toStatus(fmt.Errorf("private DB detail: %w", tc.err))
			})
			if status.Code(got) != tc.want || strings.Contains(got.Error(), "private DB detail") {
				t.Fatalf("gRPC error = %v, want %s without DB details", got, tc.want)
			}
		})
	}
}
