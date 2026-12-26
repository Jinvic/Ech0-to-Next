package next

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/source"
)

type Source struct {
	*Client
}

func (s *Source) GetEcho(ctx context.Context, id string) (*model.Echo, error) {
	dto, _, err := s.getEchoDTO(ctx, id)
	if err != nil {
		if errors.Is(err, errNotFound) {
			return nil, source.ErrNotFound
		}
		return nil, err
	}
	if kind := strings.TrimSpace(dto.Kind); kind != "" && kind != model.KindEcho {
		return nil, source.ErrSkip
	}
	if strings.EqualFold(strings.TrimSpace(dto.Status), "draft") {
		return nil, source.ErrSkip
	}
	echo := mapEcho(*dto)
	return &echo, nil
}

func (s *Source) DownloadFile(ctx context.Context, att model.Attachment) (string, string, []byte, error) {
	if att.SourceFileID == "" {
		return "", "", nil, fmt.Errorf("missing source file id")
	}
	name, contentType := att.Name, att.ContentType
	if name == "" || contentType == "" {
		if meta, err := s.getFile(ctx, att.SourceFileID); err == nil {
			if name == "" {
				name = meta.Label
			}
			if contentType == "" {
				contentType = meta.MimeType
			}
		}
	}
	resp, err := s.http.Do(ctx, http.MethodGet, "/files/"+att.SourceFileID+"/content", nil, "")
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusFound {
		loc := resp.Header.Get("Location")
		if loc == "" {
			return "", "", nil, fmt.Errorf("file redirect missing location")
		}
		return s.downloadURL(ctx, loc, name, contentType, att.SourceFileID)
	}
	if resp.StatusCode >= 300 {
		body, _ := httputil.ReadLimited(resp.Body, 1<<20)
		return "", "", nil, httputil.StatusFromResponse(resp, body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return "", "", nil, err
	}
	if name == "" {
		name = att.SourceFileID
	}
	if contentType == "" {
		contentType = resp.Header.Get("Content-Type")
	}
	return name, contentType, data, nil
}

func (s *Source) downloadURL(ctx context.Context, rawURL, name, contentType, fallback string) (string, string, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", nil, err
	}
	resp, err := s.http.DoRequest(req)
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := httputil.ReadLimited(resp.Body, 1<<20)
		return "", "", nil, httputil.StatusFromResponse(resp, body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return "", "", nil, err
	}
	if name == "" {
		name = fallback
	}
	if contentType == "" {
		contentType = resp.Header.Get("Content-Type")
	}
	return name, contentType, data, nil
}

func mapEcho(in echoDTO) model.Echo {
	out := model.Echo{
		ID:        in.ID,
		Content:   in.Content,
		Layout:    in.Layout,
		Private:   nextPrivate(in.Visibility),
		CreatedAt: parseCreateTime(in.CreateTime),
	}
	for _, tag := range in.Tags {
		if label := strings.TrimSpace(tag.Label); label != "" {
			out.Tags = append(out.Tags, label)
		}
	}
	for _, item := range in.Attachments {
		out.Attachments = append(out.Attachments, model.Attachment{
			SourceFileID: item.File.ID,
			Name:         item.File.Label,
			ContentType:  item.File.MimeType,
			Size:         item.File.Size.Int64(),
			SortOrder:    item.Position,
			URL:          item.File.URL,
		})
	}
	sort.SliceStable(out.Attachments, func(i, j int) bool {
		if out.Attachments[i].SortOrder == out.Attachments[j].SortOrder {
			return out.Attachments[i].SourceFileID < out.Attachments[j].SourceFileID
		}
		return out.Attachments[i].SortOrder < out.Attachments[j].SortOrder
	})
	if in.Extension != nil && strings.TrimSpace(in.Extension.Type) != "" {
		schema := in.Extension.SchemaVersion
		if schema == 0 {
			schema = 1
		}
		out.Extension = &model.Extension{
			Type:          model.MapNextExtensionType(in.Extension.Type),
			SchemaVersion: schema,
			Payload:       in.Extension.Payload,
		}
	}
	return out
}

func nextPrivate(visibility string) bool {
	switch strings.ToLower(strings.TrimSpace(visibility)) {
	case "private", "protected":
		return true
	default:
		return false
	}
}

func parseCreateTime(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts.UTC().Unix()
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC().Unix()
	}
	return 0
}
