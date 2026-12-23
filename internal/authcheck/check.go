package authcheck

import (
	"context"
	"fmt"
	"strings"

	"github.com/Jinvic/ech0-to-next/internal/sink/next"
	"github.com/Jinvic/ech0-to-next/internal/source/legacy"
)

var (
	LegacyScopes = []string{"echo:read", "echo:private", "file:read"}
	NextScopes   = []string{"echo:read", "echo:write", "file:read", "file:write"}
)

type Result struct {
	LegacyUsername string
	NextUsername   string
	NextAudience   string
}

func Verify(ctx context.Context, source *legacy.Client, sink *next.Client) (*Result, error) {
	session, err := sink.Session(ctx)
	if err != nil {
		return nil, err
	}
	if missing := Missing(session.Scopes, NextScopes); len(missing) > 0 {
		return nil, fmt.Errorf("next token missing scopes: %s", strings.Join(missing, ", "))
	}

	token, err := source.InspectToken()
	if err != nil {
		return nil, err
	}
	if missing := Missing(token.Scopes, LegacyScopes); len(missing) > 0 {
		return nil, fmt.Errorf("legacy token missing scopes: %s", strings.Join(missing, ", "))
	}
	if err := source.ProbeAuth(ctx); err != nil {
		return nil, fmt.Errorf("legacy token probe: %w", err)
	}
	return &Result{
		LegacyUsername: token.Username,
		NextUsername:   session.Username,
		NextAudience:   session.Audience,
	}, nil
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
