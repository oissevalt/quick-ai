package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestParseParametersLaterValuesWin(t *testing.T) {
	p, err := parseParameters([]string{"temperature = 0.2, max_tokens = 10", "temperature = 0.7, extra.top_k = 40"})
	if err != nil {
		t.Fatal(err)
	}
	if *p.Temperature != 0.7 || *p.MaxTokens != 10 || p.Extra["top_k"] != int64(40) {
		t.Errorf("got temperature %v, max_tokens %v, extra %v", *p.Temperature, *p.MaxTokens, p.Extra)
	}
}

func TestParseParametersRejectsUnknownKeys(t *testing.T) {
	_, err := parseParameters([]string{"temprature = 0.2"})
	if err == nil || err.Error() != `--parameters "temprature = 0.2": unknown parameter temprature` {
		t.Errorf("got %v", err)
	}
}

func TestParseParametersHidesTheWrapperFromSyntaxErrors(t *testing.T) {
	_, err := parseParameters([]string{"temperature = "})
	if err == nil || strings.Contains(err.Error(), "line 1") || !strings.HasPrefix(err.Error(), `--parameters "temperature = ": temperature: `) {
		t.Errorf("got %v", err)
	}
}

func TestTrimTOMLPosition(t *testing.T) {
	for in, want := range map[string]string{
		`toml: line 1 (last key "p.top_p"): bad value`: "top_p: bad value",
		`toml: line 1 (last key "p"): bad value`:       "bad value",
		`toml: line 1: bad value`:                      "bad value",
		`something else`:                               "something else",
	} {
		if got := trimTOMLPosition(errString(in)); got != want {
			t.Errorf("trimTOMLPosition(%q) = %q, want %q", in, got, want)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestMergeOverridesFieldByField(t *testing.T) {
	base := Parameters{
		Temperature: ptr(0.1), TopP: ptr(0.9), Stop: []string{"a"},
		LogitBias: map[string]int64{"1": 1}, Extra: map[string]any{"top_k": 1, "min_p": 0.1},
	}
	over := Parameters{Temperature: ptr(0.5), Stop: []string{"b"}, Extra: map[string]any{"top_k": 2}}
	got := base.merge(over)
	want := Parameters{
		Temperature: ptr(0.5), TopP: ptr(0.9), Stop: []string{"b"},
		LogitBias: map[string]int64{"1": 1}, Extra: map[string]any{"top_k": 2, "min_p": 0.1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if base.Extra["top_k"] != 1 {
		t.Error("merge changed the base's extra map")
	}
}

func TestMergeEveryField(t *testing.T) {
	over := Parameters{
		Temperature: ptr(1.0), TopP: ptr(1.0), MaxCompletionTokens: ptr[int64](1), MaxTokens: ptr[int64](1),
		ReasoningEffort: ptr("low"), Verbosity: ptr("low"), FrequencyPenalty: ptr(1.0), PresencePenalty: ptr(1.0),
		Seed: ptr[int64](1), Stop: []string{"x"}, ResponseFormat: ptr("text"), ServiceTier: ptr("flex"),
		LogitBias: map[string]int64{"1": 1}, Extra: map[string]any{"k": 1},
	}
	if got := (Parameters{}).merge(over); !reflect.DeepEqual(got, over) {
		t.Errorf("merging into empty: got %+v", got)
	}
	if got := over.merge(Parameters{}); !reflect.DeepEqual(got, over) {
		t.Errorf("merging empty in: got %+v", got)
	}
	if got := (Parameters{}).merge(Parameters{}); got.Extra != nil {
		t.Errorf("extra should stay nil, got %v", got.Extra)
	}
}

func decodeBody(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRequestBody(t *testing.T) {
	p := Parameters{
		Temperature: ptr(0.3), Seed: ptr[int64](9007199254740993), ResponseFormat: ptr("json_object"),
		Extra: map[string]any{"top_k": 40, "model": "ignored", "temperature": 1},
	}
	data, err := requestBody("m1", "sys", "hi", p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"seed":9007199254740993`) {
		t.Errorf("seed lost precision: %s", data)
	}
	body := decodeBody(t, data)
	want := map[string]any{
		"model":           "m1",
		"stream":          true,
		"temperature":     1.0,
		"top_k":           40.0,
		"seed":            9007199254740993.0,
		"response_format": map[string]any{"type": "json_object"},
		"messages": []any{
			map[string]any{"role": "system", "content": "sys"},
			map[string]any{"role": "user", "content": "hi"},
		},
	}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("got %v\nwant %v", body, want)
	}
}

func TestRequestBodyRejectsUnknownResponseFormat(t *testing.T) {
	_, err := requestBody("m", "s", "i", Parameters{ResponseFormat: ptr("xml")})
	if err == nil || err.Error() != `response_format must be "text" or "json_object", got "xml"` {
		t.Errorf("got %v", err)
	}
	if _, err := requestBody("m", "s", "i", Parameters{ResponseFormat: ptr("text")}); err != nil {
		t.Errorf("text: %v", err)
	}
}
