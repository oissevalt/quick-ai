package main

import (
	"fmt"
	"maps"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/shared"
)

// Parameters are the model settings sent with a request. They are read from
// [program] and overridden key by key by a template's `parameters`. A nil
// field is left out of the request so the backend's default applies.
type Parameters struct {
	Temperature         *float64         `toml:"temperature"`
	TopP                *float64         `toml:"top_p"`
	MaxCompletionTokens *int64           `toml:"max_completion_tokens"`
	MaxTokens           *int64           `toml:"max_tokens"`
	ReasoningEffort     *string          `toml:"reasoning_effort"`
	Verbosity           *string          `toml:"verbosity"`
	FrequencyPenalty    *float64         `toml:"frequency_penalty"`
	PresencePenalty     *float64         `toml:"presence_penalty"`
	Seed                *int64           `toml:"seed"`
	Stop                []string         `toml:"stop"`
	ResponseFormat      *string          `toml:"response_format"`
	ServiceTier         *string          `toml:"service_tier"`
	LogitBias           map[string]int64 `toml:"logit_bias"`
	// Extra fields merged into the request body as-is, for backend-specific
	// options such as top_k or min_p.
	Extra map[string]any `toml:"extra"`
}

func pick[T any](base, over *T) *T {
	if over != nil {
		return over
	}
	return base
}

// merge returns p with every field set in o taking precedence.
func (p Parameters) merge(o Parameters) Parameters {
	r := Parameters{
		Temperature:         pick(p.Temperature, o.Temperature),
		TopP:                pick(p.TopP, o.TopP),
		MaxCompletionTokens: pick(p.MaxCompletionTokens, o.MaxCompletionTokens),
		MaxTokens:           pick(p.MaxTokens, o.MaxTokens),
		ReasoningEffort:     pick(p.ReasoningEffort, o.ReasoningEffort),
		Verbosity:           pick(p.Verbosity, o.Verbosity),
		FrequencyPenalty:    pick(p.FrequencyPenalty, o.FrequencyPenalty),
		PresencePenalty:     pick(p.PresencePenalty, o.PresencePenalty),
		Seed:                pick(p.Seed, o.Seed),
		Stop:                p.Stop,
		ResponseFormat:      pick(p.ResponseFormat, o.ResponseFormat),
		ServiceTier:         pick(p.ServiceTier, o.ServiceTier),
		LogitBias:           p.LogitBias,
	}
	if o.Stop != nil {
		r.Stop = o.Stop
	}
	if o.LogitBias != nil {
		r.LogitBias = o.LogitBias
	}
	if p.Extra != nil || o.Extra != nil {
		r.Extra = maps.Clone(p.Extra)
		if r.Extra == nil {
			r.Extra = map[string]any{}
		}
		maps.Copy(r.Extra, o.Extra)
	}
	return r
}

// apply sets the parameters on the request and returns the request options
// carrying the extra fields.
func (p Parameters) apply(req *openai.ChatCompletionNewParams) ([]option.RequestOption, error) {
	if p.Temperature != nil {
		req.Temperature = openai.Float(*p.Temperature)
	}
	if p.TopP != nil {
		req.TopP = openai.Float(*p.TopP)
	}
	if p.MaxCompletionTokens != nil {
		req.MaxCompletionTokens = openai.Int(*p.MaxCompletionTokens)
	}
	if p.MaxTokens != nil {
		req.MaxTokens = openai.Int(*p.MaxTokens)
	}
	if p.ReasoningEffort != nil {
		req.ReasoningEffort = shared.ReasoningEffort(*p.ReasoningEffort)
	}
	if p.Verbosity != nil {
		req.Verbosity = openai.ChatCompletionNewParamsVerbosity(*p.Verbosity)
	}
	if p.FrequencyPenalty != nil {
		req.FrequencyPenalty = openai.Float(*p.FrequencyPenalty)
	}
	if p.PresencePenalty != nil {
		req.PresencePenalty = openai.Float(*p.PresencePenalty)
	}
	if p.Seed != nil {
		req.Seed = openai.Int(*p.Seed)
	}
	if p.Stop != nil {
		req.Stop = openai.ChatCompletionNewParamsStopUnion{OfStringArray: p.Stop}
	}
	if p.ResponseFormat != nil {
		switch *p.ResponseFormat {
		case "text":
			req.ResponseFormat.OfText = &shared.ResponseFormatTextParam{}
		case "json_object":
			req.ResponseFormat.OfJSONObject = &shared.ResponseFormatJSONObjectParam{}
		default:
			return nil, fmt.Errorf("response_format must be \"text\" or \"json_object\", got %q", *p.ResponseFormat)
		}
	}
	if p.ServiceTier != nil {
		req.ServiceTier = openai.ChatCompletionNewParamsServiceTier(*p.ServiceTier)
	}
	if p.LogitBias != nil {
		req.LogitBias = p.LogitBias
	}
	var opts []option.RequestOption
	for k, v := range p.Extra {
		opts = append(opts, option.WithJSONSet(k, v))
	}
	return opts, nil
}
