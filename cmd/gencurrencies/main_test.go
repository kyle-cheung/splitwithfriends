package main

import (
	"bytes"
	"os"
	"testing"
)

const generatedPath = "../../web/src/lib/currencyData.generated.ts"

// TestGeneratedFileIsCurrent fails when internal/domain's currency data changed
// without regenerating the frontend copy.
func TestGeneratedFileIsCurrent(t *testing.T) {
	want, err := render()
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	got, err := os.ReadFile(generatedPath)
	if err != nil {
		t.Fatalf("read %s: %v", generatedPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; run `go generate ./internal/domain`", generatedPath)
	}
}
