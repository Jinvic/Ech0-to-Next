package sync

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/sink"
	"github.com/Jinvic/ech0-to-next/internal/source"
	"github.com/Jinvic/ech0-to-next/internal/store"
)

type fakeSource struct {
	echoes map[string]model.Echo
	files  map[string][]byte
}

func (f *fakeSource) GetEcho(_ context.Context, id string) (*model.Echo, error) {
	echo, ok := f.echoes[id]
	if !ok {
		return nil, source.ErrNotFound
	}
	cp := echo
	return &cp, nil
}

func (f *fakeSource) DownloadFile(_ context.Context, att model.Attachment) (string, string, []byte, error) {
	data, ok := f.files[att.FileID]
	if !ok {
		return "", "", nil, fmt.Errorf("missing file %s", att.FileID)
	}
	return att.Name, att.ContentType, data, nil
}

type fakeSink struct {
	echoes     map[string]sink.TargetEcho
	contents   map[string]sink.WriteInput
	files      map[string]bool
	tags       map[string]string
	nextEcho   int
	nextFile   int
	updates    int
	creates    int
	deletes    int
	failUpdate int
	rateLeft   int
}

func newFakeSink() *fakeSink {
	return &fakeSink{
		echoes:   map[string]sink.TargetEcho{},
		contents: map[string]sink.WriteInput{},
		files:    map[string]bool{},
		tags:     map[string]string{},
	}
}

func (f *fakeSink) maybeRate() error {
	if f.rateLeft > 0 {
		f.rateLeft--
		return &httputil.StatusError{Status: 429, Body: "slow down", RetryAfter: time.Millisecond}
	}
	return nil
}

func sameEchoID(a, b string) bool {
	if a == b {
		return true
	}
	for _, alias := range model.NextEchoIDAliases(a) {
		if alias == b {
			return true
		}
	}
	for _, alias := range model.NextEchoIDAliases(b) {
		if alias == a {
			return true
		}
	}
	return false
}

func (f *fakeSink) lookupEcho(id string) (sink.TargetEcho, bool) {
	if echo, ok := f.echoes[id]; ok {
		return echo, true
	}
	for key, item := range f.echoes {
		if sameEchoID(key, id) || sameEchoID(item.ID, id) {
			return item, true
		}
	}
	return sink.TargetEcho{}, false
}

func (f *fakeSink) GetEcho(_ context.Context, id string) (*sink.TargetEcho, error) {
	if err := f.maybeRate(); err != nil {
		return nil, err
	}
	echo, ok := f.lookupEcho(id)
	if !ok {
		return nil, sink.ErrNotFound
	}
	cp := echo
	return &cp, nil
}

func (f *fakeSink) CreateEcho(_ context.Context, in sink.WriteInput) (*sink.TargetEcho, error) {
	if err := f.maybeRate(); err != nil {
		return nil, err
	}
	f.nextEcho++
	f.creates++
	id := fmt.Sprintf("echo_%d", f.nextEcho)
	echo := sink.TargetEcho{ID: id, Version: 1}
	f.echoes[id] = echo
	f.contents[id] = in
	return &echo, nil
}

func (f *fakeSink) UpdateEcho(_ context.Context, id string, version int64, in sink.WriteInput) (*sink.TargetEcho, error) {
	if err := f.maybeRate(); err != nil {
		return nil, err
	}
	if f.failUpdate > 0 {
		f.failUpdate--
		return nil, &httputil.StatusError{Status: 409, Body: "conflict"}
	}
	echo, ok := f.lookupEcho(id)
	if !ok {
		return nil, sink.ErrNotFound
	}
	if echo.Version != version {
		return nil, &httputil.StatusError{Status: 409, Body: "stale"}
	}
	echo.Version++
	f.echoes[echo.ID] = echo
	f.contents[echo.ID] = in
	f.updates++
	return &echo, nil
}

func (f *fakeSink) DeleteEcho(_ context.Context, id string) error {
	if err := f.maybeRate(); err != nil {
		return err
	}
	if echo, ok := f.lookupEcho(id); ok {
		delete(f.echoes, echo.ID)
		delete(f.contents, echo.ID)
	}
	f.deletes++
	return nil
}

func (f *fakeSink) EnsureTag(_ context.Context, label string) (string, error) {
	if err := f.maybeRate(); err != nil {
		return "", err
	}
	if id, ok := f.tags[label]; ok {
		return id, nil
	}
	id := "tag_" + label
	f.tags[label] = id
	return id, nil
}

func (f *fakeSink) UploadFile(_ context.Context, name, _ string, _ []byte) (string, error) {
	if err := f.maybeRate(); err != nil {
		return "", err
	}
	f.nextFile++
	id := fmt.Sprintf("file_%d", f.nextFile)
	f.files[id] = true
	_ = name
	return id, nil
}

func (f *fakeSink) FileMatches(context.Context, string, string, string) (bool, error) {
	return true, nil
}

func (f *fakeSink) FileExists(_ context.Context, id string) (bool, error) {
	if err := f.maybeRate(); err != nil {
		return false, err
	}
	if f.files[id] {
		return true, nil
	}
	for key, ok := range f.files {
		if !ok {
			continue
		}
		for _, alias := range model.NextFileIDAliases(id) {
			if alias == key {
				return true, nil
			}
		}
		for _, alias := range model.NextFileIDAliases(key) {
			if alias == id {
				return true, nil
			}
		}
	}
	return false, nil
}

func newEngine(t *testing.T, src *fakeSource, dst *fakeSink, started time.Time) (*Engine, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.EnsureStarted(context.Background(), store.DirectionLegacyToNext, started); err != nil {
		t.Fatal(err)
	}
	return &Engine{
		Source:       src,
		Sink:         dst,
		Store:        st,
		StartedAt:    started,
		Direction:    store.DirectionLegacyToNext,
		ProbeCapsule: true,
	}, st
}

func TestUpsertCreatesAndIsIdempotent(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{
		echoes: map[string]model.Echo{
			"src-1": {ID: "src-1", Content: "hello", CreatedAt: 200, Tags: []string{"daily"}},
		},
		files: map[string][]byte{},
	}
	dst := newFakeSink()
	engine, st := newEngine(t, src, dst, started)
	ctx := context.Background()

	if err := engine.Upsert(ctx, "src-1"); err != nil {
		t.Fatal(err)
	}
	if dst.creates != 1 {
		t.Fatalf("creates = %d", dst.creates)
	}
	if err := engine.Upsert(ctx, "src-1"); err != nil {
		t.Fatal(err)
	}
	if dst.creates != 1 || dst.updates != 0 {
		t.Fatalf("idempotent upsert created=%d updated=%d", dst.creates, dst.updates)
	}
	mapping, err := st.GetEchoMapByLegacy(ctx, "src-1")
	if err != nil || mapping == nil {
		t.Fatalf("mapping = %+v err=%v", mapping, err)
	}
}

func TestUpsertOverwritesTarget(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{
		echoes: map[string]model.Echo{
			"src-1": {ID: "src-1", Content: "v1", CreatedAt: 200},
		},
	}
	dst := newFakeSink()
	engine, _ := newEngine(t, src, dst, started)
	ctx := context.Background()
	if err := engine.Upsert(ctx, "src-1"); err != nil {
		t.Fatal(err)
	}
	src.echoes["src-1"] = model.Echo{ID: "src-1", Content: "v2", CreatedAt: 200}
	if err := engine.Upsert(ctx, "src-1"); err != nil {
		t.Fatal(err)
	}
	if dst.updates != 1 {
		t.Fatalf("updates = %d", dst.updates)
	}
}

func TestDeleteFollowsSource(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{echoes: map[string]model.Echo{
		"src-1": {ID: "src-1", Content: "hello", CreatedAt: 200},
	}}
	dst := newFakeSink()
	engine, st := newEngine(t, src, dst, started)
	ctx := context.Background()
	if err := engine.Upsert(ctx, "src-1"); err != nil {
		t.Fatal(err)
	}
	if err := engine.Delete(ctx, "src-1"); err != nil {
		t.Fatal(err)
	}
	if dst.deletes != 1 {
		t.Fatalf("deletes = %d", dst.deletes)
	}
	mapping, err := st.GetEchoMapByLegacy(ctx, "src-1")
	if err != nil {
		t.Fatal(err)
	}
	if mapping != nil {
		t.Fatal("mapping should be removed")
	}
}

func TestSkipHistoricalUnlessCapsuleMapped(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{echoes: map[string]model.Echo{
		"old-1": {ID: "old-1", Content: "history", CreatedAt: 50},
	}}
	dst := newFakeSink()
	engine, _ := newEngine(t, src, dst, started)
	if err := engine.Upsert(context.Background(), "old-1"); err != nil {
		t.Fatal(err)
	}
	if dst.creates != 0 {
		t.Fatal("historical echo should not be created")
	}
}

func TestCapsuleHitUpdatesImportedEcho(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{echoes: map[string]model.Echo{
		"old-1": {ID: "old-1", Content: "imported-updated", CreatedAt: 50},
	}}
	dst := newFakeSink()
	capsuleID := model.CapsuleEchoID("old-1")
	dst.echoes[capsuleID] = sink.TargetEcho{ID: capsuleID, Version: 3}
	engine, st := newEngine(t, src, dst, started)
	ctx := context.Background()
	if err := engine.Upsert(ctx, "old-1"); err != nil {
		t.Fatal(err)
	}
	if dst.creates != 0 || dst.updates != 1 {
		t.Fatalf("creates=%d updates=%d", dst.creates, dst.updates)
	}
	mapping, err := st.GetEchoMapByLegacy(ctx, "old-1")
	if err != nil || mapping == nil || mapping.NextEchoID != model.CanonicalNextEchoID(capsuleID) {
		t.Fatalf("mapping = %+v err=%v", mapping, err)
	}
}

func TestRetryOn429(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{echoes: map[string]model.Echo{
		"src-1": {ID: "src-1", Content: "hello", CreatedAt: 200},
	}}
	dst := newFakeSink()
	dst.rateLeft = 2
	engine, _ := newEngine(t, src, dst, started)
	if err := engine.Upsert(context.Background(), "src-1"); err != nil {
		t.Fatal(err)
	}
	if dst.creates != 1 {
		t.Fatalf("creates = %d", dst.creates)
	}
}

func TestUploadsAttachments(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{
		echoes: map[string]model.Echo{
			"src-1": {
				ID:        "src-1",
				Content:   "pic",
				CreatedAt: 200,
				Attachments: []model.Attachment{
					{FileID: "file-a", Name: "a.png", ContentType: "image/png", SortOrder: 0},
				},
			},
		},
		files: map[string][]byte{"file-a": []byte("png")},
	}
	dst := newFakeSink()
	engine, _ := newEngine(t, src, dst, started)
	if err := engine.Upsert(context.Background(), "src-1"); err != nil {
		t.Fatal(err)
	}
	if dst.nextFile != 1 {
		t.Fatalf("uploads = %d", dst.nextFile)
	}
}

func TestReverseUsesExistingMapping(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{
		echoes: map[string]model.Echo{
			"echo_abc": {ID: "echo_abc", Content: "from-next", CreatedAt: 200},
		},
	}
	dst := newFakeSink()
	dst.echoes["legacy-1"] = sink.TargetEcho{ID: "legacy-1", Version: 0}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.EnsureStarted(ctx, store.DirectionNextToLegacy, started); err != nil {
		t.Fatal(err)
	}
	if err := st.PutEchoMap(ctx, store.EchoMap{
		LegacyEchoID: "legacy-1", NextEchoID: "echo_abc", ContentHash: "old", LegacyCreatedAt: 200, NextCreatedAt: 200,
	}); err != nil {
		t.Fatal(err)
	}
	engine := &Engine{
		Source:       src,
		Sink:         dst,
		Store:        st,
		StartedAt:    started,
		Direction:    store.DirectionNextToLegacy,
		ProbeCapsule: false,
	}
	if err := engine.Upsert(ctx, "echo_abc"); err != nil {
		t.Fatal(err)
	}
	if dst.creates != 0 || dst.updates != 1 {
		t.Fatalf("creates=%d updates=%d", dst.creates, dst.updates)
	}
	if err := engine.Delete(ctx, "echo_abc"); err != nil {
		t.Fatal(err)
	}
	if dst.deletes != 1 {
		t.Fatalf("deletes = %d", dst.deletes)
	}
	mapping, err := st.GetEchoMapByNext(ctx, "echo_abc")
	if err != nil {
		t.Fatal(err)
	}
	if mapping != nil {
		t.Fatal("mapping should be removed")
	}
}

func TestReverseSkipsHistoricalUnmapped(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{echoes: map[string]model.Echo{
		"echo_old": {ID: "echo_old", Content: "history", CreatedAt: 50},
	}}
	dst := newFakeSink()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.EnsureStarted(context.Background(), store.DirectionNextToLegacy, started); err != nil {
		t.Fatal(err)
	}
	engine := &Engine{
		Source:       src,
		Sink:         dst,
		Store:        st,
		StartedAt:    started,
		Direction:    store.DirectionNextToLegacy,
		ProbeCapsule: false,
	}
	if err := engine.Upsert(context.Background(), "echo_old"); err != nil {
		t.Fatal(err)
	}
	if dst.creates != 0 {
		t.Fatal("historical next echo should not be created")
	}
}

func TestConflictRetriesWithFreshVersion(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{echoes: map[string]model.Echo{
		"src-1": {ID: "src-1", Content: "v1", CreatedAt: 200},
	}}
	dst := newFakeSink()
	engine, _ := newEngine(t, src, dst, started)
	ctx := context.Background()
	if err := engine.Upsert(ctx, "src-1"); err != nil {
		t.Fatal(err)
	}
	src.echoes["src-1"] = model.Echo{ID: "src-1", Content: "v2", CreatedAt: 200}
	dst.failUpdate = 1
	if err := engine.Upsert(ctx, "src-1"); err != nil {
		t.Fatal(err)
	}
	if dst.updates != 1 {
		t.Fatalf("updates = %d", dst.updates)
	}
}

type matchingSink struct {
	*fakeSink
	match bool
}

func (s matchingSink) FileMatches(context.Context, string, string, string) (bool, error) {
	return s.match, nil
}

func TestReverseReuploadsMismatchedLegacyFile(t *testing.T) {
	started := time.Unix(100, 0).UTC()
	src := &fakeSource{
		echoes: map[string]model.Echo{
			"echo_abc": {
				ID:        "echo_abc",
				Content:   "pic",
				CreatedAt: 200,
				Attachments: []model.Attachment{
					{FileID: "file_next", Name: "a.jpg", ContentType: "image/jpeg", SortOrder: 0},
				},
			},
		},
		files: map[string][]byte{"file_next": []byte("jpeg")},
	}
	dst := matchingSink{fakeSink: newFakeSink(), match: false}
	dst.echoes["legacy-1"] = sink.TargetEcho{ID: "legacy-1"}
	dst.files["legacy-file"] = true
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.EnsureStarted(ctx, store.DirectionNextToLegacy, started); err != nil {
		t.Fatal(err)
	}
	if err := st.PutEchoMap(ctx, store.EchoMap{
		LegacyEchoID: "legacy-1", NextEchoID: "echo_abc", ContentHash: "old", LegacyCreatedAt: 200, NextCreatedAt: 200,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutFileMap(ctx, store.FileMap{LegacyFileID: "legacy-file", NextFileID: "file_next"}); err != nil {
		t.Fatal(err)
	}
	engine := &Engine{
		Source:       src,
		Sink:         dst,
		Store:        st,
		StartedAt:    started,
		Direction:    store.DirectionNextToLegacy,
		ProbeCapsule: false,
	}
	if err := engine.Upsert(ctx, "echo_abc"); err != nil {
		t.Fatal(err)
	}
	if dst.nextFile != 1 {
		t.Fatalf("uploads = %d", dst.nextFile)
	}
	mapped, err := st.GetFileMapByNext(ctx, "file_next")
	if err != nil || mapped == nil || mapped.LegacyFileID == "legacy-file" {
		t.Fatalf("file map = %+v err=%v", mapped, err)
	}
}
