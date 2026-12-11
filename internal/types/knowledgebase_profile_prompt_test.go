package types

import (
	"strings"
	"testing"
)

// The profile is the knowledge base's machine-written self-introduction. It
// must reach the answering model, otherwise it was generated for nothing.
func TestKnowledgeBaseProfilePrompt_rendersScope(t *testing.T) {
	profile := &KnowledgeBaseProfile{
		Gist:             "介绍公司的产品与售后政策",
		Topics:           []string{"产品", "售后"},
		TypicalQuestions: []string{"保修多久？", "怎么退货？"},
	}
	got := profile.KnowledgeBaseProfilePrompt()
	for _, want := range []string{"介绍公司的产品与售后政策", "产品", "售后", "保修多久？", "怎么退货？"} {
		if !strings.Contains(got, want) {
			t.Fatalf("prompt = %q, want it to contain %q", got, want)
		}
	}
}

// An empty profile must not add a section to the prompt.
func TestKnowledgeBaseProfilePrompt_emptyRendersNothing(t *testing.T) {
	var nilProfile *KnowledgeBaseProfile
	if got := nilProfile.KnowledgeBaseProfilePrompt(); got != "" {
		t.Fatalf("prompt = %q, want empty", got)
	}
	if got := (&KnowledgeBaseProfile{}).KnowledgeBaseProfilePrompt(); got != "" {
		t.Fatalf("prompt = %q, want empty", got)
	}
}

// The lists are bounded: a profile must not be able to flood the prompt.
func TestKnowledgeBaseProfilePrompt_boundsTheLists(t *testing.T) {
	topics := make([]string, 0, KnowledgeBaseProfileMaxTopics+5)
	for i := 0; i < KnowledgeBaseProfileMaxTopics+5; i++ {
		topics = append(topics, "topic")
	}
	questions := make([]string, 0, KnowledgeBaseProfileMaxQuestions+5)
	for i := 0; i < KnowledgeBaseProfileMaxQuestions+5; i++ {
		questions = append(questions, "question")
	}
	profile := &KnowledgeBaseProfile{Topics: topics, TypicalQuestions: questions}
	got := profile.KnowledgeBaseProfilePrompt()
	if n := strings.Count(got, "topic"); n != KnowledgeBaseProfileMaxTopics {
		t.Fatalf("topics rendered = %d, want %d", n, KnowledgeBaseProfileMaxTopics)
	}
	if n := strings.Count(got, "question"); n != KnowledgeBaseProfileMaxQuestions {
		t.Fatalf("questions rendered = %d, want %d", n, KnowledgeBaseProfileMaxQuestions)
	}
}
