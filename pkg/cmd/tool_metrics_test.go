package cmd

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/domain/toolmetrics"
	"github.com/stretchr/testify/require"
)

func TestStartToolMetrics_Disabled(t *testing.T) {
	rec, stop, err := startToolMetrics(t.Context(), config.ToolMetricsConfig{}, nil)
	require.NoError(t, err)
	require.Nil(t, rec)
	require.NotNil(t, stop)
	stop()
}

// 停止する関数は、バッファに残ったイベントを送り切ってから戻る。
func TestStartToolMetrics_StopDeliversBufferedEvents(t *testing.T) {
	mr := miniredis.RunT(t)
	cfg := config.ToolMetricsConfig{
		Enabled: true,
		Type:    config.ToolMetricsTypeRedis,
		Redis:   &config.ToolMetricsRedis{Stream: "tool-metrics"},
	}.WithDefaults()
	rec, stop, err := startToolMetrics(
		t.Context(), cfg, &config.RedisConfig{Addrs: []string{mr.Addr()}},
	)
	require.NoError(t, err)
	require.NotNil(t, rec)

	rec.Record(t.Context(), &toolmetrics.Event{MessageId: "a", Tool: "create_invoice"})
	stop()

	entries, err := mr.Stream("tool-metrics")
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestStartToolMetrics_ConnectError(t *testing.T) {
	mr := miniredis.RunT(t)
	addr := mr.Addr()
	mr.Close()
	cfg := config.ToolMetricsConfig{
		Enabled: true,
		Type:    config.ToolMetricsTypeRedis,
		Redis:   &config.ToolMetricsRedis{},
	}
	_, _, err := startToolMetrics(t.Context(), cfg, &config.RedisConfig{Addrs: []string{addr}})
	require.ErrorContains(t, err, "tool metrics")
}
