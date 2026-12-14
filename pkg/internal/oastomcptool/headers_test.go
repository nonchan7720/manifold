package oastomcptool

import (
	"context"
	"testing"

	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/stretchr/testify/require"
)

func TestBuildEffectiveHeaders(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		token   string
		want    map[string]string
	}{
		{
			name:    "nil headers without token",
			headers: nil,
			want:    map[string]string{},
		},
		{
			name:    "keys are canonicalized",
			headers: map[string]string{"x-api-version": "2", "authorization": "Bearer static"},
			want:    map[string]string{"X-Api-Version": "2", "Authorization": "Bearer static"},
		},
		{
			name:    "caller token replaces a lowercase authorization key",
			headers: map[string]string{"authorization": "Bearer static", "x-api-version": "2"},
			token:   "caller",
			want:    map[string]string{"Authorization": "Bearer caller", "X-Api-Version": "2"},
		},
		{
			name:    "caller token is added when no authorization is configured",
			headers: map[string]string{"x-api-version": "2"},
			token:   "caller",
			want:    map[string]string{"Authorization": "Bearer caller", "X-Api-Version": "2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.token != "" {
				ctx = contexts.ToRequestAuthHeader(ctx, tt.token)
			}
			require.Equal(t, tt.want, buildEffectiveHeaders(ctx, tt.headers))
		})
	}
}

func TestBuildEffectiveHeaders_DoesNotMutateInput(t *testing.T) {
	headers := map[string]string{"authorization": "Bearer static"}
	ctx := contexts.ToRequestAuthHeader(context.Background(), "caller")
	_ = buildEffectiveHeaders(ctx, headers)
	require.Equal(t, map[string]string{"authorization": "Bearer static"}, headers)
}
