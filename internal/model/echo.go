package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const (
	VisibilityPublic  = "public"
	VisibilityPrivate = "private"

	KindEcho = "echo"
)

// Echo is the direction-agnostic snapshot used by the sync engine.
type Echo struct {
	ID          string
	Content     string
	Layout      string
	Private     bool
	Tags        []string
	Attachments []Attachment
	Extension   *Extension
	CreatedAt   int64
}

type Attachment struct {
	SourceFileID string
	Name         string
	ContentType  string
	Size         int64
	SortOrder    int
	URL          string
	StorageType  string
}

type Extension struct {
	Type          string
	SchemaVersion int
	Payload       map[string]any
}

func (e Echo) Visibility() string {
	if e.Private {
		return VisibilityPrivate
	}
	return VisibilityPublic
}

func (e Echo) Hash() string {
	type hashAttachment struct {
		SourceFileID string `json:"source_file_id"`
		Name         string `json:"name"`
		SortOrder    int    `json:"sort_order"`
	}
	tags := append([]string(nil), e.Tags...)
	sort.Strings(tags)
	atts := make([]hashAttachment, 0, len(e.Attachments))
	for _, a := range e.Attachments {
		atts = append(atts, hashAttachment{
			SourceFileID: a.SourceFileID,
			Name:         a.Name,
			SortOrder:    a.SortOrder,
		})
	}
	sort.Slice(atts, func(i, j int) bool {
		if atts[i].SortOrder == atts[j].SortOrder {
			return atts[i].SourceFileID < atts[j].SourceFileID
		}
		return atts[i].SortOrder < atts[j].SortOrder
	})
	payload := map[string]any{
		"id":          e.ID,
		"content":     e.Content,
		"layout":      normalizeLayout(e.Layout),
		"private":     e.Private,
		"tags":        tags,
		"attachments": atts,
		"extension":   e.Extension,
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func normalizeLayout(layout string) string {
	layout = strings.TrimSpace(layout)
	if layout == "" {
		return "waterfall"
	}
	return layout
}

func (e Echo) Validate() error {
	if strings.TrimSpace(e.ID) == "" {
		return fmt.Errorf("echo id is required")
	}
	return nil
}
