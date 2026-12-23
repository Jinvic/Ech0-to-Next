package sync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/sink"
	"github.com/Jinvic/ech0-to-next/internal/source"
	"github.com/Jinvic/ech0-to-next/internal/store"
)

type Engine struct {
	Source    source.Source
	Sink      sink.Sink
	Store     *store.Store
	StartedAt time.Time
	Log       *slog.Logger
}

func (e *Engine) Handle(ctx context.Context, kind, sourceEchoID string) error {
	switch kind {
	case store.JobDelete:
		return e.Delete(ctx, sourceEchoID)
	default:
		return e.Upsert(ctx, sourceEchoID)
	}
}

func (e *Engine) Upsert(ctx context.Context, sourceEchoID string) error {
	var echo *model.Echo
	err := withRetry(ctx, func() error {
		got, err := e.Source.GetEcho(ctx, sourceEchoID)
		if err != nil {
			return err
		}
		echo = got
		return nil
	})
	if errors.Is(err, source.ErrNotFound) {
		return e.Delete(ctx, sourceEchoID)
	}
	if err != nil {
		return err
	}

	mapping, err := e.Store.GetEchoMap(ctx, sourceEchoID)
	if err != nil {
		return err
	}
	if mapping == nil {
		mapping, err = e.probeCapsule(ctx, sourceEchoID, echo.CreatedAt)
		if err != nil {
			return err
		}
		if mapping == nil && echo.CreatedAt > 0 && echo.CreatedAt < e.StartedAt.Unix() {
			e.log().Info("skip historical echo", "source_echo_id", sourceEchoID)
			return nil
		}
	}

	hash := echo.Hash()
	if mapping != nil && mapping.ContentHash == hash {
		return nil
	}

	tagIDs, fileIDs, err := e.prepareRefs(ctx, *echo)
	if err != nil {
		return err
	}
	in := sink.WriteInput{Echo: *echo, TagIDs: tagIDs, TargetFileIDs: fileIDs}

	if mapping == nil {
		var created *sink.TargetEcho
		err := withRetry(ctx, func() error {
			got, err := e.Sink.CreateEcho(ctx, in)
			if err != nil {
				return err
			}
			created = got
			return nil
		})
		if err != nil {
			return err
		}
		return e.Store.PutEchoMap(ctx, store.EchoMap{
			SourceEchoID:    sourceEchoID,
			TargetEchoID:    created.ID,
			TargetVersion:   created.Version,
			ContentHash:     hash,
			SourceCreatedAt: echo.CreatedAt,
		})
	}

	return e.overwrite(ctx, mapping, in, hash, echo.CreatedAt)
}

func (e *Engine) overwrite(ctx context.Context, mapping *store.EchoMap, in sink.WriteInput, hash string, createdAt int64) error {
	var current *sink.TargetEcho
	err := withRetry(ctx, func() error {
		got, err := e.Sink.GetEcho(ctx, mapping.TargetEchoID)
		if err != nil {
			return err
		}
		current = got
		return nil
	})
	if errors.Is(err, sink.ErrNotFound) {
		var created *sink.TargetEcho
		err := withRetry(ctx, func() error {
			got, err := e.Sink.CreateEcho(ctx, in)
			if err != nil {
				return err
			}
			created = got
			return nil
		})
		if err != nil {
			return err
		}
		return e.Store.PutEchoMap(ctx, store.EchoMap{
			SourceEchoID:    mapping.SourceEchoID,
			TargetEchoID:    created.ID,
			TargetVersion:   created.Version,
			ContentHash:     hash,
			SourceCreatedAt: createdAt,
		})
	}
	if err != nil {
		return err
	}

	updated, err := e.updateWithVersion(ctx, mapping.TargetEchoID, current.Version, in)
	if err != nil {
		return err
	}
	return e.Store.PutEchoMap(ctx, store.EchoMap{
		SourceEchoID:    mapping.SourceEchoID,
		TargetEchoID:    updated.ID,
		TargetVersion:   updated.Version,
		ContentHash:     hash,
		SourceCreatedAt: createdAt,
	})
}

func (e *Engine) updateWithVersion(ctx context.Context, id string, version int64, in sink.WriteInput) (*sink.TargetEcho, error) {
	var updated *sink.TargetEcho
	err := withRetry(ctx, func() error {
		got, err := e.Sink.UpdateEcho(ctx, id, version, in)
		if err != nil {
			return err
		}
		updated = got
		return nil
	})
	if err == nil {
		return updated, nil
	}
	var se *httputil.StatusError
	if !errors.As(err, &se) || !se.Conflict() {
		return nil, err
	}
	var current *sink.TargetEcho
	if err := withRetry(ctx, func() error {
		got, err := e.Sink.GetEcho(ctx, id)
		if err != nil {
			return err
		}
		current = got
		return nil
	}); err != nil {
		return nil, err
	}
	err = withRetry(ctx, func() error {
		got, err := e.Sink.UpdateEcho(ctx, id, current.Version, in)
		if err != nil {
			return err
		}
		updated = got
		return nil
	})
	return updated, err
}

func (e *Engine) Delete(ctx context.Context, sourceEchoID string) error {
	mapping, err := e.Store.GetEchoMap(ctx, sourceEchoID)
	if err != nil {
		return err
	}
	targetID := ""
	if mapping != nil {
		targetID = mapping.TargetEchoID
	} else {
		capsuleID := model.CapsuleEchoID(sourceEchoID)
		var target *sink.TargetEcho
		err := withRetry(ctx, func() error {
			got, err := e.Sink.GetEcho(ctx, capsuleID)
			if err != nil {
				return err
			}
			target = got
			return nil
		})
		if err != nil && !errors.Is(err, sink.ErrNotFound) {
			return err
		}
		if target != nil {
			targetID = target.ID
		}
	}
	if targetID == "" {
		return e.Store.DeleteEchoMap(ctx, sourceEchoID)
	}
	if err := withRetry(ctx, func() error {
		return e.Sink.DeleteEcho(ctx, targetID)
	}); err != nil {
		return err
	}
	return e.Store.DeleteEchoMap(ctx, sourceEchoID)
}

func (e *Engine) probeCapsule(ctx context.Context, sourceEchoID string, createdAt int64) (*store.EchoMap, error) {
	capsuleID := model.CapsuleEchoID(sourceEchoID)
	var target *sink.TargetEcho
	err := withRetry(ctx, func() error {
		got, err := e.Sink.GetEcho(ctx, capsuleID)
		if err != nil {
			return err
		}
		target = got
		return nil
	})
	if errors.Is(err, sink.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	mapping := store.EchoMap{
		SourceEchoID:    sourceEchoID,
		TargetEchoID:    target.ID,
		TargetVersion:   target.Version,
		ContentHash:     "",
		SourceCreatedAt: createdAt,
	}
	if err := e.Store.PutEchoMap(ctx, mapping); err != nil {
		return nil, err
	}
	return &mapping, nil
}

func (e *Engine) prepareRefs(ctx context.Context, echo model.Echo) ([]string, []string, error) {
	tagIDs := make([]string, 0, len(echo.Tags))
	for _, label := range echo.Tags {
		var id string
		err := withRetry(ctx, func() error {
			got, err := e.Sink.EnsureTag(ctx, label)
			if err != nil {
				return err
			}
			id = got
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		tagIDs = append(tagIDs, id)
	}

	fileIDs := make([]string, 0, len(echo.Attachments))
	for _, att := range echo.Attachments {
		id, err := e.ensureFile(ctx, att)
		if err != nil {
			return nil, nil, err
		}
		fileIDs = append(fileIDs, id)
	}
	return tagIDs, fileIDs, nil
}

func (e *Engine) ensureFile(ctx context.Context, att model.Attachment) (string, error) {
	if att.SourceFileID == "" {
		return "", fmt.Errorf("attachment missing source file id")
	}
	mapped, err := e.Store.GetFileMap(ctx, att.SourceFileID)
	if err != nil {
		return "", err
	}
	if mapped != nil {
		var exists bool
		err := withRetry(ctx, func() error {
			ok, err := e.Sink.FileExists(ctx, mapped.TargetFileID)
			exists = ok
			return err
		})
		if err != nil {
			return "", err
		}
		if exists {
			return mapped.TargetFileID, nil
		}
	}

	capsuleID := model.CapsuleFileID(att.SourceFileID)
	var exists bool
	err = withRetry(ctx, func() error {
		ok, err := e.Sink.FileExists(ctx, capsuleID)
		exists = ok
		return err
	})
	if err != nil {
		return "", err
	}
	if exists {
		if err := e.Store.PutFileMap(ctx, store.FileMap{SourceFileID: att.SourceFileID, TargetFileID: capsuleID}); err != nil {
			return "", err
		}
		return capsuleID, nil
	}

	var name, contentType string
	var data []byte
	err = withRetry(ctx, func() error {
		n, ct, b, err := e.Source.DownloadFile(ctx, att)
		if err != nil {
			return err
		}
		name, contentType, data = n, ct, b
		return nil
	})
	if err != nil {
		return "", err
	}
	var targetID string
	err = withRetry(ctx, func() error {
		id, err := e.Sink.UploadFile(ctx, name, contentType, data)
		if err != nil {
			return err
		}
		targetID = id
		return nil
	})
	if err != nil {
		return "", err
	}
	if err := e.Store.PutFileMap(ctx, store.FileMap{SourceFileID: att.SourceFileID, TargetFileID: targetID}); err != nil {
		return "", err
	}
	return targetID, nil
}

func (e *Engine) log() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.Default()
}
