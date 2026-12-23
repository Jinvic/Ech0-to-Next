package source

import (
	"context"
	"errors"

	"github.com/Jinvic/ech0-to-next/internal/model"
)

var ErrNotFound = errors.New("echo not found")

// Source reads Echo snapshots from the origin instance.
type Source interface {
	GetEcho(ctx context.Context, id string) (*model.Echo, error)
	ListCreatedSince(ctx context.Context, createdAt int64) ([]model.Echo, error)
	ListCreatedBefore(ctx context.Context, createdAt int64) ([]model.Echo, error)
	DownloadFile(ctx context.Context, att model.Attachment) (name, contentType string, data []byte, err error)
}
