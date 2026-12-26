package sink

import (
	"context"
	"errors"

	"github.com/Jinvic/ech0-to-next/internal/model"
)

var ErrNotFound = errors.New("target echo not found")

type TargetEcho struct {
	ID      string
	Version int64
}

type WriteInput struct {
	Echo          model.Echo
	TagIDs        []string
	TargetFileIDs []string
}

// Sink writes Echo snapshots to the destination instance.
type Sink interface {
	GetEcho(ctx context.Context, id string) (*TargetEcho, error)
	CreateEcho(ctx context.Context, in WriteInput) (*TargetEcho, error)
	UpdateEcho(ctx context.Context, id string, version int64, in WriteInput) (*TargetEcho, error)
	DeleteEcho(ctx context.Context, id string) error
	EnsureTag(ctx context.Context, label string) (string, error)
	UploadFile(ctx context.Context, name, contentType string, data []byte) (string, error)
	FileExists(ctx context.Context, id string) (bool, error)
	FileMatches(ctx context.Context, id, name, contentType string) (bool, error)
}
