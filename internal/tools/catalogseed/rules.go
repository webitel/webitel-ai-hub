package main

import (
	"path"
	"slices"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/model"
)

// rule says what a model whose name matches pattern is. A provider list lacks
// it or tells it only in part: Vertex and OpenAI report no types at all, and
// Gemini reports its speech models as text models.
type rule struct {
	pattern string
	typ     int16
	unit    int16
	// reported is the type the provider list gives such a model, if it gives any.
	// Empty means the list is not asked.
	reported aiprovider.CapabilityType
	// batch is the most texts of one embedding call, zero for other types.
	batch int
}

// skip marks models the service has no use for.
func skip(pattern string) rule { return rule{pattern: pattern} }

func llm(pattern string) rule {
	return rule{pattern: pattern, typ: model.TypeLLM, unit: model.UnitTokens, reported: aiprovider.CapabilityTypeLLM}
}

func embedding(pattern string, batch int) rule {
	return rule{
		pattern: pattern, typ: model.TypeEmbedding, unit: model.UnitTokens,
		reported: aiprovider.CapabilityTypeEmbedding, batch: batch,
	}
}

// geminiRules differ between the tiers only in the size of an embedding batch.
func geminiRules(batch int) []rule {
	return []rule{
		// An alias moves to another model, with another price, without notice.
		skip("*-latest"),
		skip("*-image*"),
		skip("*-banana-*"),
		skip("*-omni-*"),
		skip("*-robotics-*"),
		skip("*-computer-use-*"),
		skip("*-translate*"),
		skip("*-transcribe*"),
		// It answers over the Decisions API, not with text.
		skip("gemini-decision-*"),
		// It has no BidiGenerateContent and is billed by the minute.
		skip("gemini-live-duplex-*"),
		embedding("gemini-embedding-*", batch),
		{pattern: "gemini-*-tts*", typ: model.TypeTTS, unit: model.UnitTokens, reported: aiprovider.CapabilityTypeLLM},
		{pattern: "gemini-*-live*", typ: model.TypeRealtime, unit: model.UnitTokens, reported: aiprovider.CapabilityTypeRealtime},
		{pattern: "gemini-*-native-audio-*", typ: model.TypeRealtime, unit: model.UnitTokens, reported: aiprovider.CapabilityTypeRealtime},
		// The documentation has it open a Live session, so the list is not asked.
		// https://aistudio.google.com/docs/models/gemini-live-1
		{pattern: "gemini-live-*", typ: model.TypeRealtime, unit: model.UnitTokens},
		llm("gemini-*"),
	}
}

// rules are read from the top; the first match wins. A model without a match
// stays out of the catalog, so a new family needs a decision here.
var rules = map[aiprovider.Descriptor][]rule{
	{Provider: "gemini", Tier: aiprovider.TierConsumer}: geminiRules(100),
	// Vertex takes one text per embedding call.
	{Provider: "gemini", Tier: aiprovider.TierEnterprise}: geminiRules(1),
	{Provider: "cohere", Tier: aiprovider.TierConsumer}: {
		skip("*-nightly"),
		skip("*-translate-*"),
		skip("embed-*-image"),
		// https://docs.cohere.com/reference/embed
		embedding("embed-*", 96),
		{pattern: "rerank-*", typ: model.TypeReranker, unit: model.UnitSearchUnits, reported: aiprovider.CapabilityTypeReranker},
		llm("command-*"),
		llm("north-*"),
	},
}

// catalogRow applies the rules to one model of a provider list. The reason is
// set when the model stays out of the catalog.
func catalogRow(d aiprovider.Descriptor, m aiprovider.Model) (row model.Model, reason string) {
	if m.Deprecated {
		return row, "deprecated"
	}

	i := slices.IndexFunc(rules[d], func(r rule) bool {
		ok, _ := path.Match(r.pattern, m.Name)

		return ok
	})
	if i < 0 {
		return row, "no rule"
	}

	r := rules[d][i]

	switch {
	case r.typ == 0:
		return row, "skipped by " + r.pattern
	case r.reported != "" && len(m.Types) > 0 && !slices.Contains(m.Types, r.reported):
		return row, "the provider does not offer it as " + string(r.reported)
	}

	capabilities := make(map[string]any)

	for name, limit := range map[string]int{
		model.CapabilityInputTokens:  m.InputTokenLimit,
		model.CapabilityOutputTokens: m.OutputTokenLimit,
		model.CapabilityBatchInputs:  r.batch,
	} {
		if limit > 0 {
			capabilities[name] = limit
		}
	}

	return model.Model{Name: m.Name, Type: r.typ, UnitType: r.unit, Capabilities: capabilities}, ""
}
