package types

import (
	"database/sql/driver"
	"encoding/json"
	"strings"
)

// AnswerConfig holds the answer-stage instructions of a knowledge base.
//
// Why this exists: WeKnora already lets a KB carry instructions for each
// ingestion pipeline (image interpretation, question generation, graph
// extraction, KB description). All of them steer *ingestion*. None of them
// reaches the moment the model composes an answer, so a KB that says "答给
// 客户看，先给结论再给依据" had nowhere to say it.
//
// AnswerConfig is that missing slot. It is appended to the stable system
// prompt of both answering paths (the Agent path and the ordinary QA path),
// so the same KB yields the same answer regardless of which one served it.
type AnswerConfig struct {
	// Instructions is free-form guidance for the answering model: the
	// audience, the tone, the structure of the answer, caveats that must
	// accompany it. It is appended verbatim, so it must not be able to
	// override the source-data boundary rules.
	Instructions string `yaml:"instructions,omitempty" json:"instructions,omitempty"`
}

// HasInstructions reports whether the config carries any guidance.
func (c *AnswerConfig) HasInstructions() bool {
	return c != nil && strings.TrimSpace(c.Instructions) != ""
}

// Normalize trims the instruction text.
func (c *AnswerConfig) Normalize() {
	if c == nil {
		return
	}
	c.Instructions = strings.TrimSpace(c.Instructions)
}

// Value implements driver.Valuer.
func (c AnswerConfig) Value() (driver.Value, error) { return json.Marshal(c) }

// Scan implements sql.Scanner.
func (c *AnswerConfig) Scan(value interface{}) error {
	return scanJSONColumn(value, c, "knowledge base answer config")
}

// AnswerInstructionsPrompt renders the answer-stage instructions as a system
// prompt fragment. It returns an empty string when there is nothing to say,
// so callers can append it unconditionally.
//
// The fragment is deliberately labelled as operator guidance rather than
// retrieved content: it sits next to the source-data boundary rules, so the
// model reads it as a policy statement, not as something a document said.
func (c *AnswerConfig) AnswerInstructionsPrompt() string {
	if !c.HasInstructions() {
		return ""
	}
	return "Knowledge base answer instructions:\n" + strings.TrimSpace(c.Instructions)
}
