package config

import (
	"strings"
	"testing"
)

func TestConfigMCPHTTPDefaults(t *testing.T) {
	cfg := Load()
	if !cfg.MCPHTTPEnabled || cfg.MCPAuthRequired || len(cfg.MCPAllowedOrigins) != 0 {
		t.Errorf("unexpected MCP defaults: enabled=%v auth=%v origins=%v", cfg.MCPHTTPEnabled, cfg.MCPAuthRequired, cfg.MCPAllowedOrigins)
	}
	if cfg.MCPFreeRateLimit != 5 || cfg.MCPFreeDailyQuota != 50 {
		t.Errorf("unexpected MCP limits: %d/min, %d/day", cfg.MCPFreeRateLimit, cfg.MCPFreeDailyQuota)
	}
}

func TestConfigMCPAuthFollowsAPIAuthUnlessSet(t *testing.T) {
	t.Setenv("PLEWTUS_AUTH_REQUIRED", "true")
	if !Load().MCPAuthRequired {
		t.Error("locking the API should lock /mcp too")
	}
	t.Setenv("PLEWTUS_MCP_AUTH_REQUIRED", "false")
	if Load().MCPAuthRequired {
		t.Error("PLEWTUS_MCP_AUTH_REQUIRED=false should open /mcp")
	}
}

func TestConfigMCPOriginsAreChecked(t *testing.T) {
	t.Setenv("PLEWTUS_MCP_ALLOWED_ORIGINS", "https://claude.ai, *, claude.ai, https://x.com/path")
	cfg := Load()
	if len(cfg.MCPAllowedOrigins) != 4 {
		t.Fatalf("origins: %v", cfg.MCPAllowedOrigins)
	}
	warnings := strings.Join(cfg.Warnings, "\n")
	for _, bad := range []string{`"claude.ai"`, `"https://x.com/path"`} {
		if !strings.Contains(warnings, bad) {
			t.Errorf("expected a warning for %s; got:\n%s", bad, warnings)
		}
	}
	if strings.Contains(warnings, `"https://claude.ai"`) || strings.Contains(warnings, `"*"`) {
		t.Errorf("valid entries should not warn:\n%s", warnings)
	}
}
