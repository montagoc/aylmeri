package catalog

import (
	"context"
	"os"
	"testing"
)

// With AYLMERI_LIVE_CATALOG=1 this prints what is found on the real
// machine. It asserts nothing about which tools are installed.
func TestLiveCatalogue(t *testing.T) {
	if os.Getenv("AYLMERI_LIVE_CATALOG") == "" {
		t.Skip("set AYLMERI_LIVE_CATALOG=1 to list the tools on this machine")
	}
	for _, tool := range List(context.Background(), nil) {
		if tool.Installed {
			t.Logf("%-12s %-22s %-18s %s", tool.Integration, tool.Name, tool.Version, tool.Path)
		}
	}
}
