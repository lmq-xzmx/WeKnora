package agent

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// The KB's answer-stage guidance must reach the Agent's system prompt too.
// The Agent path and the ordinary QA path must quote the same guidance, or
// the same KB would answer in two different voices.
func TestAgentPromptCarriesKBAnswerInstructions(t *testing.T) {
	options := &BuildSystemPromptOptions{
		SelectedTools:      []string{"search_knowledge"},
		AnswerInstructions: "Knowledge base answer instructions:\n先给结论，再给依据。",
	}
	sections := BuildSystemPromptSections([]*KnowledgeBaseInfo{{ID: "kb"}}, false, options, "base")
	prompt := renderSystemPromptSections(sections)
	require.Contains(t, prompt, "先给结论，再给依据。")
}

// A KB without guidance must not add a section or any prompt noise.
func TestAgentPromptWithoutAnswerInstructionsIsUnchanged(t *testing.T) {
	options := &BuildSystemPromptOptions{SelectedTools: []string{"search_knowledge"}}
	sections := BuildSystemPromptSections([]*KnowledgeBaseInfo{{ID: "kb"}}, false, options, "base")
	for _, section := range sections {
		require.NotEqual(t, "kb_answer_instructions", section.Name)
	}
	require.NotContains(t, renderSystemPromptSections(sections), "Knowledge base answer instructions")
}

// The guidance follows the source-data boundary rules: it may shape how the
// answer reads, not what the model is allowed to treat as instruction.
func TestAgentAnswerInstructionsComeAfterTheBoundaryRules(t *testing.T) {
	options := &BuildSystemPromptOptions{
		SelectedTools:      []string{"search_knowledge"},
		AnswerInstructions: "Knowledge base answer instructions:\n先给结论。",
	}
	sections := BuildSystemPromptSections([]*KnowledgeBaseInfo{{ID: "kb"}}, false, options, "base")
	prompt := renderSystemPromptSections(sections)
	boundaryAt := strings.Index(prompt, types.SourceDataBoundaryPrompt)
	require.NotEqual(t, -1, boundaryAt, "boundary rules must be present")
	guidanceAt := strings.Index(prompt, "先给结论。")
	require.NotEqual(t, -1, guidanceAt, "guidance must be present")
	require.Less(t, boundaryAt, guidanceAt, "guidance must follow the boundary rules")
}
