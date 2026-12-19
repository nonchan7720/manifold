package config

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestServer_EffectiveOAuth2(t *testing.T) {
	configured := &OAuth2{ClientID: "configured"}
	discovered := &OAuth2{ClientID: "discovered"}

	t.Run("nil when neither is set", func(t *testing.T) {
		require.Nil(t, (&Server{}).EffectiveOAuth2())
		require.Nil(t, (*Server)(nil).EffectiveOAuth2())
	})
	t.Run("discovered is used and the field is untouched", func(t *testing.T) {
		s := &Server{}
		s.SetDiscoveredOAuth2(discovered)
		require.Same(t, discovered, s.EffectiveOAuth2())
		require.Nil(t, s.OAuth2)
	})
	t.Run("configured wins over discovered", func(t *testing.T) {
		s := &Server{OAuth2: configured}
		s.SetDiscoveredOAuth2(discovered)
		require.Same(t, configured, s.EffectiveOAuth2())
	})
	t.Run("first discovered value wins", func(t *testing.T) {
		s := &Server{}
		first := &OAuth2{ClientID: "first"}
		second := &OAuth2{ClientID: "second"}
		require.Same(t, first, s.SetDiscoveredOAuth2(first))
		require.Same(t, first, s.SetDiscoveredOAuth2(second))
		require.Same(t, first, s.EffectiveOAuth2())
	})
	t.Run("configured is returned from set", func(t *testing.T) {
		s := &Server{OAuth2: configured}
		require.Same(t, configured, s.SetDiscoveredOAuth2(discovered))
	})
	t.Run("concurrent set and get", func(t *testing.T) {
		s := &Server{}
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(2)
			go func() { defer wg.Done(); s.SetDiscoveredOAuth2(discovered) }()
			go func() { defer wg.Done(); _ = s.EffectiveOAuth2() }()
		}
		wg.Wait()
		require.Same(t, discovered, s.EffectiveOAuth2())
	})
}
