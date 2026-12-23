package model

import (
	"strings"

	"uuid"
)

const (
	nextEchoPrefix = "echo_"
	nextFilePrefix = "file_"
)

// CanonicalNextEchoID stores Next echo IDs in the API wire form echo_<uuid>.
func CanonicalNextEchoID(raw string) string {
	return canonicalNextID(raw, nextEchoPrefix)
}

// CanonicalNextFileID stores Next file IDs in the API wire form file_<uuid>.
func CanonicalNextFileID(raw string) string {
	return canonicalNextID(raw, nextFilePrefix)
}

// NextEchoIDAliases returns lookup keys for a Next echo ID, including the
// prefixed form and the bare UUID.
func NextEchoIDAliases(raw string) []string {
	return nextIDAliases(raw, nextEchoPrefix)
}

// NextFileIDAliases returns lookup keys for a Next file ID, including the
// prefixed form and the bare UUID.
func NextFileIDAliases(raw string) []string {
	return nextIDAliases(raw, nextFilePrefix)
}

func canonicalNextID(raw, prefix string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(raw, prefix); ok {
		if id, err := uuid.Parse(rest); err == nil {
			return prefix + id.String()
		}
		return raw
	}
	if id, err := uuid.Parse(raw); err == nil {
		return prefix + id.String()
	}
	return raw
}

func nextIDAliases(raw, prefix string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	add := func(v string) {
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	add(raw)
	canon := canonicalNextID(raw, prefix)
	add(canon)
	if rest, ok := strings.CutPrefix(canon, prefix); ok {
		add(rest)
	}
	if rest, ok := strings.CutPrefix(raw, prefix); ok {
		add(rest)
	}
	return out
}
