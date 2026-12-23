package model

import (
	"crypto/sha1"
	"fmt"

	"uuid"
)

const (
	capsuleNamespace = "c3e9a54e-4b3a-4f1e-9d1a-6c8b7f2e0d41"
	capsuleSource    = "ech0-legacy"
)

// CapsuleID returns the deterministic UUID used by Ech0-Next legacy import.
func CapsuleID(entityKind, externalID string) string {
	ns := uuid.MustParse(capsuleNamespace)
	return uuidV5(ns, capsuleSource+":"+entityKind+":"+externalID).String()
}

func CapsuleEchoID(oldEchoID string) string {
	return CapsuleID("echo", oldEchoID)
}

func CapsuleFileID(oldFileID string) string {
	return CapsuleID("file", oldFileID)
}

func uuidV5(namespace uuid.UUID, name string) uuid.UUID {
	h := sha1.New()
	_, _ = h.Write(namespace[:])
	_, _ = h.Write([]byte(name))
	sum := h.Sum(nil)
	var out uuid.UUID
	copy(out[:], sum[:16])
	out[6] = (out[6] & 0x0f) | 0x50
	out[8] = (out[8] & 0x3f) | 0x80
	return out
}

func ParseUUID(raw string) (string, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse uuid: %w", err)
	}
	return id.String(), nil
}
