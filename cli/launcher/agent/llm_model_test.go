// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tagsServer is an Ollama with these /api/tags models, all able to use tools.
func tagsServer(t *testing.T, tags string) string {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, tags) })
	mux.HandleFunc("/api/show", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"capabilities":["completion","tools"],"model_info":{"x.context_length":40960}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/v1"
}

// Of one family the higher version wins, even pulled earlier; across
// families the one pulled last; CNSPEC_LLM_MODEL picks one the preset has.
func TestOllamaModelChoice(t *testing.T) {
	base := tagsServer(t, `{"models":[
		{"name":"qwen3:4b","modified_at":"2026-12-06T13:06:39+01:00","details":{"parameter_size":"4.0B"}},
		{"name":"qwen3.5:4b","modified_at":"2026-11-01T10:00:00+01:00","details":{"parameter_size":"4.0B"}},
		{"name":"llama3.1:8b","modified_at":"2026-10-01T10:00:00+01:00","details":{"parameter_size":"8.0B"}}]}`)
	withPresets(t, base, closedBase(t), closedBase(t))
	probe := DetectLLM(t.Context(), func(string) string { return "" }, "")
	require.Len(t, probe.Found, 1)
	assert.Equal(t, "qwen3.5:4b", probe.Found[0].LLM.Model)

	env := map[string]string{EnvLLMModel: "llama3.1:8b"}
	probe = DetectLLM(t.Context(), func(k string) string { return env[k] }, "")
	require.Len(t, probe.Found, 1)
	assert.Equal(t, "llama3.1:8b", probe.Found[0].LLM.Model, "the variable applies to the presets")

	env[EnvLLMModel] = "mistral:7b" // a model this server does not have
	probe = DetectLLM(t.Context(), func(k string) string { return env[k] }, "")
	assert.Equal(t, "qwen3.5:4b", probe.Found[0].LLM.Model)

	// another family pulled last wins over an older version
	base = tagsServer(t, `{"models":[
		{"name":"qwen3:4b","modified_at":"2026-10-01T10:00:00+01:00"},
		{"name":"gemma4:4b","modified_at":"2026-12-01T10:00:00+01:00"}]}`)
	withPresets(t, base, closedBase(t), closedBase(t))
	probe = DetectLLM(t.Context(), func(string) string { return "" }, "")
	assert.Equal(t, "gemma4:4b", probe.Found[0].LLM.Model)
}

func TestModelVersion(t *testing.T) {
	for name, want := range map[string]string{
		"qwen3.5:4b": "qwen [3 5]", "qwen3:4b": "qwen [3]", "library/llama3.1:latest": "llama [3 1]",
		"gpt-oss:20b": " []", "deepseek-r1:8b": "deepseek-r [1]", "phi4-mini": "phi [4]",
	} {
		fam, ver := modelVersion(name)
		assert.Equal(t, want, fmt.Sprintf("%s %v", fam, ver), name)
	}
}
