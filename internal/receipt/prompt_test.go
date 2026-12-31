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

func TestDefaultExtractorModels(t *testing.T) {
	if defaultGeminiModel != "gemini-3.5-flash-lite" {
		t.Errorf("defaultGeminiModel = %q, want %q", defaultGeminiModel, "gemini-3.5-flash-lite")
	}
	if defaultOpenAIModel != "gpt-4o-mini" {
		t.Errorf("defaultOpenAIModel = %q, want %q", defaultOpenAIModel, "gpt-4o-mini")
	}
}
