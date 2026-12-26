package authcheck

import (
	"context"
	"fmt"
	"strings"

	"github.com/Jinvic/ech0-to-next/internal/config"
	"github.com/Jinvic/ech0-to-next/internal/legacy"
	"github.com/Jinvic/ech0-to-next/internal/next"
)

var (
	LegacyReadScopes  = []string{"echo:read", "echo:private", "file:read"}
	LegacyWriteScopes = []string{"echo:read", "echo:private", "echo:write", "echo:delete", "file:read", "file:write"}
	NextWriteScopes   = []string{"echo:read", "echo:write", "file:read", "file:write"}
	NextReadScopes    = []string{"echo:read", "file:read"}

	// Kept for existing tests that still refer to the forward scope sets.
	LegacyScopes = LegacyReadScopes
	NextScopes   = NextWriteScopes
)

type Result struct {
	LegacyUsername string
	NextUsername   string
	NextAudience   string
}

func Verify(ctx context.Context, direction string, legacyClient *legacy.Client, nextClient *next.Client) (*Result, error) {
	legacyNeed, nextNeed := scopesFor(direction)

	session, err := nextClient.Session(ctx)
	if err != nil {
		return nil, err
	}
	if missing := Missing(session.Scopes, nextNeed); len(missing) > 0 {
		return nil, fmt.Errorf("next token missing scopes: %s", strings.Join(missing, ", "))
	}

	token, err := legacyClient.InspectToken()
	if err != nil {
		return nil, err
	}
	if missing := Missing(token.Scopes, legacyNeed); len(missing) > 0 {
		return nil, fmt.Errorf("legacy token missing scopes: %s", strings.Join(missing, ", "))
	}
	if err := legacyClient.ProbeAuth(ctx); err != nil {
		return nil, fmt.Errorf("legacy token probe: %w", err)
	}
	return &Result{
		LegacyUsername: token.Username,
		NextUsername:   session.Username,
		NextAudience:   session.Audience,
	}, nil
}

func scopesFor(direction string) (legacyNeed, nextNeed []string) {
	if direction == config.DirectionNextToLegacy {
		return LegacyWriteScopes, NextReadScopes
	}
	return LegacyReadScopes, NextWriteScopes
}

func Missing(have, need []string) []string {
	set := make(map[string]struct{}, len(have))
	for _, scope := range have {
		set[strings.TrimSpace(scope)] = struct{}{}
	}
	var missing []string
	for _, scope := range need {
		if _, ok := set[scope]; !ok {
			missing = append(missing, scope)
		}
	}
	return missing
}
