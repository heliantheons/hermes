package grpc

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"github.com/heliantheons/common/errs"
)

// writeUserLookupError translates failures at the GetDecryptedUser RPC boundary.
func writeUserLookupError(ctx context.Context, log *slog.Logger, err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = errs.Wrap(errs.KindNotFound, "user not found", err)
	}
	errs.Record(ctx, log, err)
	return errs.ToGRPC(err)
}

func toStatus(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return status.Error(codes.NotFound, err.Error())
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return status.Error(codes.AlreadyExists, err.Error())
	}
	if st, ok := status.FromError(err); ok {
		return st.Err()
	}
	return status.Error(codes.Internal, err.Error())
}
