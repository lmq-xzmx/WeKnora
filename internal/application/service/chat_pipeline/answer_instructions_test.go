package chatpipeline

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// The KB's answer-stage guidance must reach the answering model. Without this
// the slot is another empty form: the administrator writes it, nothing reads it.
func TestAnswerInstructionsReachTheSystemPrompt(t *testing.T) {
	cm := &types.ChatManage{}
	cm.SummaryConfig.Prompt = "Custom summary {{language}} with {{contexts}}"
	cm.Language = "Chinese"
	cm.UserContent = "User request"
	cm.AnswerInstructions = "Knowledge base answer instructions:\n先给结论，再给依据。"

	messages := prepareMessagesWithHistory(cm)
	require.Len(t, messages, 2)
	require.Contains(t, messages[0].Content, "先给结论，再给依据。")
}

// The guidance sits after the source-data boundary rules: it may shape how
// the answer reads, but it must not be able to reopen a closed question.
func TestAnswerInstructionsComeAfterTheBoundaryRules(t *testing.T) {
	cm := &types.ChatManage{}
	cm.SummaryConfig.Prompt = "base"
	cm.UserContent = "User request"
	cm.AnswerInstructions = "Knowledge base answer instructions:\n先给结论。"

	messages := prepareMessagesWithHistory(cm)
	require.Len(t, messages, 2)
	content := messages[0].Content
	boundaryAt := strings.Index(content, types.SourceDataBoundaryPrompt)
	require.NotEqual(t, -1, boundaryAt, "boundary rules must be present")
	guidanceAt := strings.Index(content, "先给结论。")
	require.NotEqual(t, -1, guidanceAt, "guidance must be present")
	require.Less(t, boundaryAt, guidanceAt, "guidance must follow the boundary rules")
}

// A KB without guidance must not add noise to the prompt.
func TestNoAnswerInstructionsMeansNoPromptNoise(t *testing.T) {
	cm := &types.ChatManage{}
	cm.SummaryConfig.Prompt = "base"
	cm.UserContent = "User request"

	messages := prepareMessagesWithHistory(cm)
	require.Len(t, messages, 2)
	require.NotContains(t, messages[0].Content, "Knowledge base answer instructions")
}
