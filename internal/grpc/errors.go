package grpc

import (
	"errors"

	"gorm.io/gorm"

	"github.com/heliantheons/common/errs"
)

func toStatus(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errs.Wrap(errs.KindNotFound, "resource not found", err)
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return errs.Wrap(errs.KindConflict, "resource already exists", err)
	}
	return errs.FromGRPC(err)
}
