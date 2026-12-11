package types

import (
	"strings"
	"testing"
)

// The answer-stage slot must render nothing when it is empty, so callers can
// append it unconditionally without polluting every prompt.
func TestAnswerConfigPrompt_emptyRendersNothing(t *testing.T) {
	var nilConfig *AnswerConfig
	if nilConfig.HasInstructions() {
		t.Fatal("nil config must not report instructions")
	}
	if got := nilConfig.AnswerInstructionsPrompt(); got != "" {
		t.Fatalf("nil config prompt = %q, want empty", got)
	}
	if got := (&AnswerConfig{}).AnswerInstructionsPrompt(); got != "" {
		t.Fatalf("empty config prompt = %q, want empty", got)
	}
	if got := (&AnswerConfig{Instructions: "   \n "}).AnswerInstructionsPrompt(); got != "" {
		t.Fatalf("whitespace config prompt = %q, want empty", got)
	}
}

func TestAnswerConfigPrompt_rendersInstructions(t *testing.T) {
	cfg := &AnswerConfig{Instructions: "  先给结论，再给依据。  "}
	got := cfg.AnswerInstructionsPrompt()
	if got == "" {
		t.Fatal("instructions must render")
	}
	if want := "先给结论，再给依据。"; !strings.Contains(got, want) {
		t.Fatalf("prompt = %q, want it to contain %q", got, want)
	}
}

func TestAnswerConfigNormalize(t *testing.T) {
	cfg := &AnswerConfig{Instructions: "  话术  \n"}
	cfg.Normalize()
	if cfg.Instructions != "话术" {
		t.Fatalf("instructions = %q, want trimmed", cfg.Instructions)
	}
}
