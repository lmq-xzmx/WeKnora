package service

import (
	"context"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// collectAnswerInstructions renders the answer-stage guidance of every
// knowledge base in scope as one system-prompt fragment.
//
// It is resolved once per request, at the entry point, so the Agent path and
// the ordinary QA path quote exactly the same guidance: the same KB must not
// produce two different "house styles" depending on which pipeline answered.
//
// Knowledge bases are visited in a stable order so the rendered fragment does
// not change between runs (an unstable order would defeat prompt caching and
// make answers non-reproducible).
//
// loadKB returns nil (without an error) for a KB that cannot be read; the
// caller decides how a missing KB is reported.
func collectAnswerInstructions(
	ctx context.Context,
	kbIDs []string,
	loadKB func(context.Context, string) (*types.KnowledgeBase, error),
) string {
	if len(kbIDs) == 0 || loadKB == nil {
		return ""
	}
	unique := make(map[string]struct{}, len(kbIDs))
	for _, id := range kbIDs {
		if id = strings.TrimSpace(id); id != "" {
			unique[id] = struct{}{}
		}
	}
	if len(unique) == 0 {
		return ""
	}
	ids := make([]string, 0, len(unique))
	for id := range unique {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		kb, err := loadKB(ctx, id)
		if err != nil {
			logger.Warnf(ctx, "collectAnswerInstructions: failed to load KB %s: %v", id, err)
			continue
		}
		if kb == nil {
			continue
		}
		fragment := kb.AnswerConfig.AnswerInstructionsPrompt()
		if fragment == "" {
			continue
		}
		parts = append(parts, fragment)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "\n\n")
}

// resolveAnswerInstructions collects the answer-stage guidance for the
// ordinary QA path.
func (s *sessionService) resolveAnswerInstructions(
	ctx context.Context, kbIDs []string,
) string {
	if s == nil || s.knowledgeBaseService == nil {
		return ""
	}
	return collectAnswerInstructions(ctx, kbIDs, s.knowledgeBaseService.GetKnowledgeBaseByID)
}

// resolveAgentAnswerInstructions is the Agent-side counterpart of
// resolveAnswerInstructions. It reads the same KB-level guidance, so an
// Agent and a plain QA session bound to the same KB answer in the same voice.
func (s *agentService) resolveAgentAnswerInstructions(
	ctx context.Context, kbIDs []string,
) string {
	if s == nil || s.knowledgeBaseService == nil {
		return ""
	}
	return collectAnswerInstructions(ctx, kbIDs, s.knowledgeBaseService.GetKnowledgeBaseByID)
}

// agentAnswerKBIDs returns the knowledge bases whose answer-stage guidance
// applies to this Agent turn. It uses the same scope resolution as the
// prompt's knowledge-base block, so the guidance and the KB list the model
// sees can never describe different sets.
func (s *agentService) agentAnswerKBIDs(config *types.AgentConfig) []string {
	kbIDs, _ := knowledgeBaseScopesForPrompt(config)
	return kbIDs
}
