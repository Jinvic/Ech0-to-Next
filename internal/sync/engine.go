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
	Source       source.Source
	Sink         sink.Sink
	Store        *store.Store
	StartedAt    time.Time
	Direction    string
	ProbeCapsule bool
	Log          *slog.Logger
}

func (e *Engine) Handle(ctx context.Context, kind, originEchoID string) error {
	switch kind {
	case store.JobDelete:
		return e.Delete(ctx, originEchoID)
	default:
		return e.Upsert(ctx, originEchoID)
	}
}

func (e *Engine) reverse() bool {
	return e.Direction == store.DirectionNextToLegacy
}

func (e *Engine) Upsert(ctx context.Context, originEchoID string) error {
	var echo *model.Echo
	err := withRetry(ctx, func() error {
		got, err := e.Source.GetEcho(ctx, originEchoID)
		if err != nil {
			return err
		}
		echo = got
		return nil
	})
	if errors.Is(err, source.ErrSkip) {
		e.log().Info("skip echo", "origin_echo_id", originEchoID)
		return nil
	}
	if errors.Is(err, source.ErrNotFound) {
		return e.Delete(ctx, originEchoID)
	}
	if err != nil {
		return err
	}

	mapping, err := e.getEchoMap(ctx, originEchoID)
	if err != nil {
		return err
	}
	if mapping == nil && e.ProbeCapsule {
		mapping, err = e.probeCapsule(ctx, originEchoID, echo.CreatedAt)
		if err != nil {
			return err
		}
	}
	if mapping == nil && echo.CreatedAt > 0 && echo.CreatedAt < e.StartedAt.Unix() {
		e.log().Info("skip historical echo", "origin_echo_id", originEchoID)
		return nil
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
		return e.putEchoMap(ctx, originEchoID, created, hash, echo.CreatedAt)
	}

	return e.overwrite(ctx, mapping, in, hash, echo.CreatedAt)
}

func (e *Engine) overwrite(ctx context.Context, mapping *store.EchoMap, in sink.WriteInput, hash string, createdAt int64) error {
	targetID := e.targetEchoID(mapping)
	var current *sink.TargetEcho
	err := withRetry(ctx, func() error {
		got, err := e.Sink.GetEcho(ctx, targetID)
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
		return e.putEchoMap(ctx, e.originEchoID(mapping), created, hash, createdAt)
	}
	if err != nil {
		return err
	}

	updated, err := e.updateWithVersion(ctx, targetID, current.Version, in)
	if err != nil {
		return err
	}
	return e.putEchoMap(ctx, e.originEchoID(mapping), updated, hash, createdAt)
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

func (e *Engine) Delete(ctx context.Context, originEchoID string) error {
	mapping, err := e.getEchoMap(ctx, originEchoID)
	if err != nil {
		return err
	}
	targetID := ""
	if mapping != nil {
		targetID = e.targetEchoID(mapping)
	} else if e.ProbeCapsule {
		capsuleID := model.CapsuleEchoID(originEchoID)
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
		return e.deleteEchoMap(ctx, originEchoID)
	}
	if err := withRetry(ctx, func() error {
		return e.Sink.DeleteEcho(ctx, targetID)
	}); err != nil {
		return err
	}
	return e.deleteEchoMap(ctx, originEchoID)
}

func (e *Engine) probeCapsule(ctx context.Context, originEchoID string, createdAt int64) (*store.EchoMap, error) {
	capsuleID := model.CapsuleEchoID(originEchoID)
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
		LegacyEchoID:    originEchoID,
		NextEchoID:      target.ID,
		NextVersion:     target.Version,
		ContentHash:     "",
		LegacyCreatedAt: createdAt,
		NextCreatedAt:   createdAt,
	}
	if err := e.Store.PutEchoMap(ctx, mapping); err != nil {
		return nil, err
	}
	return e.Store.GetEchoMapByLegacy(ctx, originEchoID)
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

func (e *Engine) fileReusable(ctx context.Context, id string, att model.Attachment) (bool, error) {
	matcher, ok := e.Sink.(interface {
		FileMatches(context.Context, string, string, string) (bool, error)
	})
	if !ok {
		return true, nil
	}
	var match bool
	err := withRetry(ctx, func() error {
		got, err := matcher.FileMatches(ctx, id, att.Name, att.ContentType)
		match = got
		return err
	})
	return match, err
}

func (e *Engine) ensureFile(ctx context.Context, att model.Attachment) (string, error) {
	if att.SourceFileID == "" {
		return "", fmt.Errorf("attachment missing source file id")
	}
	mapped, err := e.getFileMap(ctx, att.SourceFileID)
	if err != nil {
		return "", err
	}
	if mapped != nil {
		targetFileID := e.targetFileID(mapped)
		var exists bool
		err := withRetry(ctx, func() error {
			ok, err := e.Sink.FileExists(ctx, targetFileID)
			exists = ok
			return err
		})
		if err != nil {
			return "", err
		}
		if exists {
			ok, err := e.fileReusable(ctx, targetFileID, att)
			if err != nil {
				return "", err
			}
			if ok {
				return targetFileID, nil
			}
		}
	}

	if e.ProbeCapsule {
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
			ok, err := e.fileReusable(ctx, capsuleID, att)
			if err != nil {
				return "", err
			}
			if ok {
				if err := e.Store.PutFileMap(ctx, store.FileMap{LegacyFileID: att.SourceFileID, NextFileID: capsuleID}); err != nil {
					return "", err
				}
				return capsuleID, nil
			}
		}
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
	if err := e.putFileMap(ctx, att.SourceFileID, targetID); err != nil {
		return "", err
	}
	return targetID, nil
}

func (e *Engine) getEchoMap(ctx context.Context, originEchoID string) (*store.EchoMap, error) {
	if e.reverse() {
		return e.Store.GetEchoMapByNext(ctx, originEchoID)
	}
	return e.Store.GetEchoMapByLegacy(ctx, originEchoID)
}

func (e *Engine) deleteEchoMap(ctx context.Context, originEchoID string) error {
	if e.reverse() {
		return e.Store.DeleteEchoMapByNext(ctx, originEchoID)
	}
	return e.Store.DeleteEchoMapByLegacy(ctx, originEchoID)
}

func (e *Engine) originEchoID(mapping *store.EchoMap) string {
	if e.reverse() {
		return mapping.NextEchoID
	}
	return mapping.LegacyEchoID
}

func (e *Engine) targetEchoID(mapping *store.EchoMap) string {
	if e.reverse() {
		return mapping.LegacyEchoID
	}
	return mapping.NextEchoID
}

func (e *Engine) putEchoMap(ctx context.Context, originEchoID string, target *sink.TargetEcho, hash string, createdAt int64) error {
	mapping := store.EchoMap{ContentHash: hash}
	if e.reverse() {
		mapping.LegacyEchoID = target.ID
		mapping.NextEchoID = originEchoID
		mapping.NextVersion = 0
		mapping.LegacyCreatedAt = createdAt
		mapping.NextCreatedAt = createdAt
	} else {
		mapping.LegacyEchoID = originEchoID
		mapping.NextEchoID = target.ID
		mapping.NextVersion = target.Version
		mapping.LegacyCreatedAt = createdAt
		mapping.NextCreatedAt = createdAt
	}
	return e.Store.PutEchoMap(ctx, mapping)
}

func (e *Engine) getFileMap(ctx context.Context, originFileID string) (*store.FileMap, error) {
	if e.reverse() {
		return e.Store.GetFileMapByNext(ctx, originFileID)
	}
	return e.Store.GetFileMapByLegacy(ctx, originFileID)
}

func (e *Engine) targetFileID(mapped *store.FileMap) string {
	if e.reverse() {
		return mapped.LegacyFileID
	}
	return mapped.NextFileID
}

func (e *Engine) putFileMap(ctx context.Context, originFileID, targetFileID string) error {
	if e.reverse() {
		return e.Store.PutFileMap(ctx, store.FileMap{LegacyFileID: targetFileID, NextFileID: originFileID})
	}
	return e.Store.PutFileMap(ctx, store.FileMap{LegacyFileID: originFileID, NextFileID: targetFileID})
}

func (e *Engine) log() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.Default()
}
