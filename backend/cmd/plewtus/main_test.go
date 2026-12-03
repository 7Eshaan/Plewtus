package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"plewtus/internal/config"
)

func TestPrintVersion(t *testing.T) {
	var buf bytes.Buffer
	printVersion(&buf)
	out := buf.String()
	if !strings.HasPrefix(out, "plewtus "+config.Version) {
		t.Errorf("version output %q does not start with %q", out, "plewtus "+config.Version)
	}
	if !strings.Contains(out, runtime.GOOS+"/"+runtime.GOARCH) {
		t.Errorf("version output %q does not name the platform", out)
	}
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Errorf("version output %q is not a single line", out)
	}
}
