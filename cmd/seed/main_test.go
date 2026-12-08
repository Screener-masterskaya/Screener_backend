package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"--check"}, &out, &errOut); code != 0 ||
		!strings.Contains(out.String(), "20 categories, 24 fact types") ||
		!strings.Contains(out.String(), "Matrix templates valid: 1") || errOut.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, &out, &errOut)
	}
}

func TestImportRequiresDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	var out, errOut bytes.Buffer
	if code := run(context.Background(), nil, &out, &errOut); code != 1 || out.Len() != 0 ||
		!strings.Contains(errOut.String(), "DATABASE_URL") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, &out, &errOut)
	}
}
