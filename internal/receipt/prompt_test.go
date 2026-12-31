package receipt

import (
	"strings"
	"testing"
)

func TestExtractionPromptListsCurrencyPrecision(t *testing.T) {
	for _, want := range []string{"JPY", "CLP", "COP", "KWD", "BHD"} {
		if !strings.Contains(extractionSystemPrompt, want) {
			t.Errorf("extraction prompt is missing %s precision guidance", want)
		}
	}
	if strings.Contains(extractionSystemPrompt, "%!") {
		t.Errorf("extraction prompt has a formatting error: %s", extractionSystemPrompt)
	}
}
