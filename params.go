package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// parseParameters decodes --parameters values. Each value is the inside of a
// TOML inline table, such as `temperature = 0.2, extra.top_k = 40`, and later
// values take precedence. Unknown keys are an error: unlike in the config
// file, a typo here would otherwise go unnoticed.
func parseParameters(values []string) (Parameters, error) {
	var r Parameters
	for _, v := range values {
		var doc struct {
			P Parameters `toml:"p"`
		}
		md, err := toml.Decode("p = {"+v+"}", &doc)
		if err != nil {
			return Parameters{}, fmt.Errorf("--parameters %q: %s", v, trimTOMLPosition(err))
		}
		if u := md.Undecoded(); len(u) > 0 {
			keys := make([]string, len(u))
			for i, k := range u {
				keys[i] = strings.Join(k[1:], ".")
			}
			return Parameters{}, fmt.Errorf("--parameters %q: unknown parameter %s", v, strings.Join(keys, ", "))
		}
		r = r.merge(doc.P)
	}
	return r, nil
}

// tomlPosition matches the start of a TOML error message, whose position and
// key refer to the `p = {...}` wrapper rather than to what the user typed.
var tomlPosition = regexp.MustCompile(`^toml: line \d+(?: \(last key "p\.?([^"]*)"\))?: `)

func trimTOMLPosition(err error) string {
	msg := err.Error()
	m := tomlPosition.FindStringSubmatch(msg)
	if m == nil {
		return msg
	}
	msg = msg[len(m[0]):]
	if m[1] != "" {
		msg = m[1] + ": " + msg
	}
	return msg
}

// Parameters are the model settings sent with a request. They are read from
// [program] and overridden key by key by a template's `parameters`. A nil
// field is left out of the request so the backend's default applies.
type Parameters struct {
	Temperature         *float64         `toml:"temperature" json:"temperature,omitempty"`
	TopP                *float64         `toml:"top_p" json:"top_p,omitempty"`
	MaxCompletionTokens *int64           `toml:"max_completion_tokens" json:"max_completion_tokens,omitempty"`
	MaxTokens           *int64           `toml:"max_tokens" json:"max_tokens,omitempty"`
	ReasoningEffort     *string          `toml:"reasoning_effort" json:"reasoning_effort,omitempty"`
	Verbosity           *string          `toml:"verbosity" json:"verbosity,omitempty"`
	FrequencyPenalty    *float64         `toml:"frequency_penalty" json:"frequency_penalty,omitempty"`
	PresencePenalty     *float64         `toml:"presence_penalty" json:"presence_penalty,omitempty"`
	Seed                *int64           `toml:"seed" json:"seed,omitempty"`
	Stop                []string         `toml:"stop" json:"stop,omitempty"`
	ResponseFormat      *string          `toml:"response_format" json:"-"`
	ServiceTier         *string          `toml:"service_tier" json:"service_tier,omitempty"`
	LogitBias           map[string]int64 `toml:"logit_bias" json:"logit_bias,omitempty"`
	// Extra fields merged into the request body as-is, for backend-specific
	// options such as top_k or min_p.
	Extra map[string]any `toml:"extra" json:"-"`
}

// requestBody builds the JSON body of a streaming Chat Completions request.
// Extra fields may add to the body or replace parameters, but not the model,
// messages or stream flag.
func requestBody(model, system, input string, p Parameters) ([]byte, error) {
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // keep large integers such as seeds exact
	if err := dec.Decode(&body); err != nil {
		return nil, err
	}
	if p.ResponseFormat != nil {
		switch *p.ResponseFormat {
		case "text", "json_object":
			body["response_format"] = map[string]string{"type": *p.ResponseFormat}
		default:
			return nil, fmt.Errorf("response_format must be \"text\" or \"json_object\", got %q", *p.ResponseFormat)
		}
	}
	maps.Copy(body, p.Extra)
	body["model"] = model
	body["messages"] = []chatMessage{{"system", system}, {"user", input}}
	body["stream"] = true
	return json.Marshal(body)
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
