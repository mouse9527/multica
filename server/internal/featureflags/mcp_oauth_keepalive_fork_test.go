// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package featureflags

import (
	"context"
	"testing"

	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// Off by default, on only together with mcp_oauth_v1, and published for the
// idle limit setting.
func TestMCPOAuthKeepAliveV1(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct{ oauth, keepAlive, want bool }{
		{false, false, false}, {true, false, false}, {false, true, false}, {true, true, true},
	} {
		provider := featureflag.NewStaticProvider()
		provider.Set(MCPOAuthV1, featureflag.Rule{Default: test.oauth})
		provider.Set(MCPOAuthKeepAliveV1, featureflag.Rule{Default: test.keepAlive})
		flags := featureflag.NewService(provider)
		if got := MCPOAuthKeepAliveV1Enabled(ctx, flags); got != test.want {
			t.Errorf("%+v: enabled = %v", test, got)
		}
		if got, ok := EvaluateFrontendPublicFlags(ctx, flags)[MCPOAuthKeepAliveV1]; !ok || got != test.want {
			t.Errorf("%+v: published %v (present %v)", test, got, ok)
		}
	}
	if MCPOAuthKeepAliveV1Enabled(ctx, featureflag.NewService(featureflag.NewStaticProvider())) {
		t.Error("mcp_oauth_keepalive_v1 must default to off")
	}
}
