/*
 * Copyright 2025 - 2026 Zigflow authors <https://github.com/zigflow/zigflow/graphs/contributors>
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package schema_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	gh "github.com/mrsimonemms/golang-helpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	upstream "github.com/zigflow/schema"
	"github.com/zigflow/zigflow/pkg/schema"
	"sigs.k8s.io/yaml"
)

func workflow(t *testing.T, task string) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{
		"document":{"dsl":"1.0.0","workflowType":"test","taskQueue":"test","version":"1.0.0"},
		"do":[{"step":`+task+`}]
	}`), &doc))
	return doc
}

func TestValidateDocumentOpenAPI(t *testing.T) {
	const document = `"document":{"endpoint":"https://example.invalid/openapi.yaml"}`
	for _, output := range []string{"raw", "content", "response"} {
		t.Run(output, func(t *testing.T) {
			doc := workflow(t, `{"call":"openapi","if":"${ true }","then":"end","with":{`+document+`,
				"operationId":"getPet","parameters":{"id":1,"filter":{"active":true},"tags":["pet"]},
				"redirect":false,"output":"`+output+`","authentication":{"bearer":{"token":"test"}}}}`)
			require.NoError(t, schema.ValidateDocument(doc))
		})
	}

	for _, endpoint := range []string{
		`"https://example.invalid/openapi.yaml"`,
		`{"uri":"https://example.invalid/openapi.yaml"}`,
		`"${ $input.documentURL }"`,
	} {
		doc := workflow(t, `{"call":"openapi","with":{
			"document":{"endpoint":`+endpoint+`},"operationId":"getPet"}}`)
		require.NoError(t, schema.ValidateDocument(doc))
	}
}

func TestValidateDocumentRejectsInvalidOpenAPI(t *testing.T) {
	const document = `"document":{"endpoint":"https://example.invalid/openapi.yaml"}`
	const required = document + `,"operationId":"getPet"`
	for _, tt := range []struct {
		name string
		task string
	}{
		{"missing with", `{"call":"openapi"}`},
		{"missing call", `{"with":{` + required + `}}`},
		{"unknown call", `{"call":"unknown","with":{` + required + `}}`},
		{"missing document", `{"call":"openapi","with":{"operationId":"getPet"}}`},
		{"missing operation", `{"call":"openapi","with":{` + document + `}}`},
		{"empty operation", `{"call":"openapi","with":{` + document + `,"operationId":""}}`},
		{"operation type", `{"call":"openapi","with":{` + document + `,"operationId":1}}`},
		{"document type", `{"call":"openapi","with":{"document":"url","operationId":"getPet"}}`},
		{"missing endpoint", `{"call":"openapi","with":{"document":{},"operationId":"getPet"}}`},
		{"endpoint type", `{"call":"openapi","with":{"document":{"endpoint":1},"operationId":"getPet"}}`},
		{"unknown task property", `{"call":"openapi","extra":true,"with":{` + required + `}}`},
		{"unknown argument", `{"call":"openapi","with":{` + required + `,"extra":true}}`},
		{"output enum", `{"call":"openapi","with":{` + required + `,"output":"json"}}`},
		{"output type", `{"call":"openapi","with":{` + required + `,"output":true}}`},
		{"redirect type", `{"call":"openapi","with":{` + required + `,"redirect":"true"}}`},
		{"parameters type", `{"call":"openapi","with":{` + required + `,"parameters":[]}}`},
		{"authentication type", `{"call":"openapi","with":{` + required + `,"authentication":"bearer"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Error(t, schema.ValidateDocument(workflow(t, tt.task)))
		})
	}
}

func TestValidateDocumentPreservesExistingValidation(t *testing.T) {
	for _, tt := range []struct {
		task  string
		valid bool
	}{
		{`{"set":{"message":"hello"}}`, true},
		{`{"call":"http","with":{"method":"GET","endpoint":"https://example.invalid"}}`, true},
		{`{"call":"activity","with":{"name":"test","taskQueue":"test"}}`, true},
		{`{"call":"grpc","with":{"proto":{"endpoint":"https://example.invalid/service.proto"},
			"service":{"name":"test","host":"example.invalid"},"method":"test"}}`, true},
		{`{"call":"http","with":{"endpoint":"https://example.invalid"}}`, false},
		{`{"call":"http","with":{"method":"GET","endpoint":"https://example.invalid","extra":1}}`, false},
		{`{"call":"activity","with":{"name":"test"}}`, false},
		{`{"call":"grpc","with":{"method":"test"}}`, false},
		{`{"set":{"message":"hello"},"extra":true}`, false},
		{`{"emit":{}}`, false},
	} {
		doc := workflow(t, tt.task)
		assert.Equal(t, tt.valid, upstream.ValidateDocument(doc) == nil, tt.task)
		assert.Equal(t, tt.valid, schema.ValidateDocument(doc) == nil, tt.task)
	}

	doc := workflow(t, `{"set":{"message":"hello"}}`)
	metadata := doc["document"].(map[string]any)
	metadata["name"] = metadata["workflowType"]
	delete(metadata, "workflowType")
	require.Error(t, schema.ValidateDocument(doc), "legacy document fields must still be rejected")
}

func TestBuildSchemaDoesNotMutateUpstream(t *testing.T) {
	original, err := upstream.BuildSchema("development", "json")
	require.NoError(t, err)
	before, err := json.Marshal(original)
	require.NoError(t, err)
	count := len(original.Defs["callTask"].OneOf)

	for range 3 {
		local, err := schema.BuildSchema("development", "json")
		require.NoError(t, err)
		call := local.Defs["callTask"]
		require.NotSame(t, original.Defs["callTask"], call)
		require.Len(t, call.OneOf, count+1)
		assert.Equal(t, "CallOpenAPI", call.OneOf[count].Title)

		// Mutating a local slice slot must not affect upstream or later builds.
		call.OneOf[0] = &jsonschema.Schema{}
		assert.NotEmpty(t, original.Defs["callTask"].OneOf[0].Title)
		local.Defs["callTask"] = original.Defs["callTask"]
		after, err := json.Marshal(local)
		require.NoError(t, err)
		assert.JSONEq(t, string(before), string(after), "all other definitions must be unchanged")
	}

	after, err := upstream.BuildSchema("development", "json")
	require.NoError(t, err)
	data, err := json.Marshal(after)
	require.NoError(t, err)
	assert.JSONEq(t, string(before), string(data))
}

func TestSchemaCommand(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			cmd := schema.NewSchemaCmd("1.2.3")
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{"--output", format})
			require.NoError(t, cmd.Execute())
			var got jsonschema.Schema
			if format == "json" {
				require.NoError(t, json.Unmarshal(out.Bytes(), &got))
			} else {
				require.NoError(t, yaml.Unmarshal(out.Bytes(), &got))
			}
			want, err := schema.BuildSchema("1.2.3", format)
			require.NoError(t, err)
			assert.Equal(t, want.ID, got.ID)
			variants := got.Defs["callTask"].OneOf
			require.NotEmpty(t, variants)
			assert.Equal(t, "CallOpenAPI", variants[len(variants)-1].Title)
			resolved, err := got.Resolve(nil)
			require.NoError(t, err)
			require.NoError(t, resolved.Validate(workflow(t, `{"call":"openapi","with":{
				"document":{"endpoint":"https://example.invalid/openapi.yaml"},"operationId":"getPet"}}`)))
		})
	}

	cmd := schema.NewSchemaCmd("development")
	cmd.SetArgs([]string{"--output", "invalid"})
	cmd.SetErr(&bytes.Buffer{})
	var fatal gh.FatalError
	require.ErrorAs(t, cmd.Execute(), &fatal)
	assert.Equal(t, "Invalid output", fatal.Msg)
}
