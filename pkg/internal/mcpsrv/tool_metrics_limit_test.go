package mcpsrv

import (
	"strconv"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// ツール名を次々に変える一覧（WebMCP のタブなど）でも、覚える名前と tool 属性の種類は増え続けない。
func TestKnownTools_IsBounded(t *testing.T) {
	known := &knownTools{}
	for i := range maxKnownTools + 10 {
		known.learnList(&mcp.ListToolsResult{Tools: []*mcp.Tool{{Name: strconv.Itoa(i)}}})
	}
	require.Len(t, known.names, maxKnownTools)
	require.Equal(t, "0", known.label("0", false))
	require.Equal(t, unknownToolLabel, known.label("new", true))
}
