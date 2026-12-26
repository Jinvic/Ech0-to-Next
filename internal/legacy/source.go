package legacy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/source"
)

type Source struct {
	*Client
}

func (s *Source) GetEcho(ctx context.Context, id string) (*model.Echo, error) {
	got, _, err := s.getEcho(ctx, id)
	if err != nil {
		if errors.Is(err, errNotFound) {
			return nil, source.ErrNotFound
		}
		return nil, err
	}
	echo := mapEcho(*got)
	return &echo, nil
}

func (s *Source) DownloadFile(ctx context.Context, att model.Attachment) (string, string, []byte, error) {
	if att.SourceFileID == "" {
		return "", "", nil, fmt.Errorf("missing source file id")
	}
	resp, err := s.http.Do(ctx, http.MethodGet, "/api/file/"+att.SourceFileID+"/stream", nil, "")
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusFound {
		loc := resp.Header.Get("Location")
		if loc == "" {
			return "", "", nil, fmt.Errorf("file redirect missing location")
		}
		return s.downloadURL(ctx, loc, att)
	}
	if resp.StatusCode >= 300 {
		body, _ := httputil.ReadLimited(resp.Body, 1<<20)
		return "", "", nil, httputil.StatusFromResponse(resp, body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return "", "", nil, err
	}
	name := att.Name
	if name == "" {
		name = att.SourceFileID
	}
	ct := att.ContentType
	if ct == "" {
		ct = resp.Header.Get("Content-Type")
	}
	return name, ct, data, nil
}

func (s *Source) downloadURL(ctx context.Context, rawURL string, att model.Attachment) (string, string, []byte, error) {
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
	name := att.Name
	if name == "" {
		name = att.SourceFileID
	}
	ct := att.ContentType
	if ct == "" {
		ct = resp.Header.Get("Content-Type")
	}
	return name, ct, data, nil
}

func mapEcho(in legacyEcho) model.Echo {
	out := model.Echo{
		ID:        in.ID,
		Content:   in.Content,
		Layout:    in.Layout,
		Private:   in.Private,
		CreatedAt: in.CreatedAt,
	}
	for _, tag := range in.Tags {
		if name := strings.TrimSpace(tag.Name); name != "" {
			out.Tags = append(out.Tags, name)
		}
	}
	for _, ef := range in.EchoFiles {
		fileID := ef.File.ID
		if fileID == "" {
			fileID = ef.FileID
		}
		out.Attachments = append(out.Attachments, model.Attachment{
			SourceFileID: fileID,
			Name:         ef.File.Name,
			ContentType:  ef.File.ContentType,
			Size:         ef.File.Size,
			SortOrder:    ef.SortOrder,
			URL:          ef.File.URL,
			StorageType:  ef.File.StorageType,
		})
	}
	sort.SliceStable(out.Attachments, func(i, j int) bool {
		if out.Attachments[i].SortOrder == out.Attachments[j].SortOrder {
			return out.Attachments[i].SourceFileID < out.Attachments[j].SourceFileID
		}
		return out.Attachments[i].SortOrder < out.Attachments[j].SortOrder
	})
	if in.Extension != nil && strings.TrimSpace(in.Extension.Type) != "" {
		out.Extension = &model.Extension{
			Type:          model.MapLegacyExtensionType(in.Extension.Type),
			SchemaVersion: 1,
			Payload:       in.Extension.Payload,
		}
	}
	return out
}
