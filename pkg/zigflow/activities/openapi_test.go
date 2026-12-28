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

package activities

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/open-workflow-specification/sdk-go/v4/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zigflow/zigflow/pkg/utils"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
)

const openAPITestDocument = `openapi: 3.0.3
info: {title: Pets, version: '1.0'}
servers:
  - url: /wrong
paths:
  /pets/{id}:
    servers:
      - url: /also-wrong
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
      - {name: q, in: query, required: true, schema: {type: string}}
    post:
      operationId: updatePet
      servers:
        - url: /api
      parameters:
        - {name: q, in: query, schema: {type: string}}
        - {name: X-Note, in: header, schema: {type: string}}
        - {name: session, in: cookie, schema: {type: string}}
      requestBody:
        required: true
        content:
          application/json:
            schema: {type: object}
      responses:
        '200': {description: OK}
`

const (
	openAPITestID   = "id"
	openAPITestName = "name"
)

func openAPITestTask(endpoint string) *model.CallOpenAPI {
	return &model.CallOpenAPI{Call: "openapi", With: model.OpenAPIArguments{
		Document:    &model.ExternalResource{Endpoint: model.NewEndpoint(endpoint)},
		OperationID: "updatePet",
		Parameters:  map[string]any{openAPITestID: "a/b ?#", "body": map[string]any{openAPITestName: "Pet"}},
	}}
}

func executeOpenAPI(t *testing.T, task *model.CallOpenAPI, state *utils.State) (converter.EncodedValue, error) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	c := &CallOpenAPI{}
	env.RegisterActivity(c.CallOpenAPIActivity)
	return env.ExecuteActivity(c.CallOpenAPIActivity, task, nil, state)
}

func TestCallOpenAPIParametersAndOutputs(t *testing.T) {
	for _, output := range []string{"", "content", "response", "raw"} {
		t.Run("output="+output, func(t *testing.T) {
			apiCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/openapi.yaml" {
					_, err := io.WriteString(w, openAPITestDocument)
					assert.NoError(t, err)
					return
				}
				apiCalls++
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/api/pets/a%2Fb%20%3F%23", r.URL.EscapedPath())
				assert.Equal(t, "hello & world", r.URL.Query().Get("q"))
				assert.Equal(t, injectedExpr, r.Header.Get("X-Note"))
				assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
				cookie, err := r.Cookie("session")
				if assert.NoError(t, err) {
					assert.Equal(t, "abc", cookie.Value)
				}
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.JSONEq(t, `{"name":"Pet","attempt":1}`, string(body))
				w.Header().Set("X-Result", "success")
				_, err = io.WriteString(w, `{"ok":true}`)
				assert.NoError(t, err)
			}))
			defer server.Close()
			task := openAPITestTask(server.URL + "/openapi.yaml")
			task.With.Output = output
			task.With.Parameters["q"] = "hello & world"
			task.With.Parameters["X-Note"] = injectedExpr
			task.With.Parameters["session"] = "abc"
			task.With.Parameters["body"] = map[string]any{openAPITestName: "Pet", "attempt": inputAttemptExpr}
			value, err := executeOpenAPI(t, task, resolvedInputsState("/parameters/body/attempt"))
			require.NoError(t, err)
			assert.Equal(t, 1, apiCalls)
			switch output {
			case "raw":
				var got string
				require.NoError(t, value.Get(&got))
				assert.Equal(t, base64.StdEncoding.EncodeToString([]byte(`{"ok":true}`)), got)
			case "response":
				var got HTTPResponse
				require.NoError(t, value.Get(&got))
				assert.Equal(t, 200, got.StatusCode)
				assert.Equal(t, "success", got.Headers["X-Result"])
				assert.Equal(t, http.MethodPost, got.Request.Method)
				assert.Equal(t, server.URL+"/api/pets/a%2Fb%20%3F%23?q=hello+%26+world", got.Request.URI)
				assert.Equal(t, map[string]any{"ok": true}, got.Content)
			default:
				var got map[string]any
				require.NoError(t, value.Get(&got))
				assert.Equal(t, map[string]any{"ok": true}, got)
			}
			assert.Equal(t, inputAttemptExpr, task.With.Parameters["body"].(map[string]any)["attempt"])
		})
	}
}

func TestCallOpenAPILargeIntegerParameters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi.yaml" {
			_, err := io.WriteString(w, openAPITestDocument)
			assert.NoError(t, err)
			return
		}
		const want = "12345678"
		assert.Equal(t, "/api/pets/"+want, r.URL.Path)
		assert.Equal(t, want, r.URL.Query().Get("q"))
		assert.Equal(t, want, r.Header.Get("X-Note"))
		cookie, err := r.Cookie("session")
		if assert.NoError(t, err) {
			assert.Equal(t, want, cookie.Value)
		}
		_, err = io.WriteString(w, `{"ok":true}`)
		assert.NoError(t, err)
	}))
	defer server.Close()

	task := openAPITestTask(server.URL + "/openapi.yaml")
	for _, key := range []string{openAPITestID, "q", "X-Note", "session"} {
		task.With.Parameters[key] = 12345678
	}
	_, err := executeOpenAPI(t, task, utils.NewState())
	require.NoError(t, err)
}

func TestCallOpenAPISwaggerBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/swagger.json" {
			_, err := io.WriteString(w, `{"swagger":"2.0","basePath":"/v2","paths":{"/pets/{id}":{
				"parameters":[{"name":"id","in":"path","required":true,"type":"integer"}],
				"put":{"operationId":"updatePet","consumes":["application/json"],"parameters":[
				{"name":"pet","in":"body","required":true,"schema":{"type":"object"}}],
				"responses":{"200":{"description":"OK"}}}}}}`)
			assert.NoError(t, err)
			return
		}
		assert.Equal(t, "/v2/pets/42", r.URL.Path)
		assert.Equal(t, http.MethodPut, r.Method)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{"name":"Rex"}`, string(body))
		_, err = io.WriteString(w, "updated")
		assert.NoError(t, err)
	}))
	defer server.Close()
	task := openAPITestTask(server.URL + "/swagger.json")
	task.With.Parameters = map[string]any{openAPITestID: "${ $input.id }", "pet": map[string]any{openAPITestName: "Rex"}}
	state := utils.NewState()
	state.Input = map[string]any{openAPITestID: 42}
	value, err := executeOpenAPI(t, task, state)
	require.NoError(t, err)
	var got string
	require.NoError(t, value.Get(&got))
	assert.Equal(t, "updated", got)
}

func TestCallOpenAPIErrorsBeforeRequest(t *testing.T) {
	tests := []struct {
		name     string
		document string
		change   func(*model.CallOpenAPI)
		want     string
	}{
		{name: "unknown operation", document: openAPITestDocument, change: func(task *model.CallOpenAPI) {
			task.With.OperationID = "missing"
		}, want: "operationId \"missing\" not found"},
		{name: "missing required parameter", document: openAPITestDocument, change: func(task *model.CallOpenAPI) {
			delete(task.With.Parameters, openAPITestID)
		}, want: "required parameter \"id\""},
		{name: "unknown parameter", document: openAPITestDocument, change: func(task *model.CallOpenAPI) {
			task.With.Parameters["typo"] = true
		}, want: "unknown parameter \"typo\""},
		{name: "missing body", document: openAPITestDocument, change: func(task *model.CallOpenAPI) {
			delete(task.With.Parameters, "body")
		}, want: "required parameter \"body\""},
		{name: "invalid document", document: "not an OpenAPI document", want: "OpenAPI document"},
		{name: "unsupported version", document: `{"openapi":"4.0.0","paths":{}}`, want: "unsupported OpenAPI version"},
		{name: "duplicate operation", document: `{"openapi":"3.0.3","paths":{
			"/a":{"get":{"operationId":"updatePet"}},"/b":{"get":{"operationId":"updatePet"}}}}`, want: "duplicate operationId"},
		{
			name: "parameter reference", document: `{"openapi":"3.0.3","paths":{
			"/a":{"get":{"operationId":"updatePet","parameters":[{"$ref":"#/components/parameters/id"}]}}}}`,
			want: "parameter references are not supported",
		},
		{name: "complex parameter", document: openAPITestDocument, change: func(task *model.CallOpenAPI) {
			task.With.Parameters["q"] = map[string]any{"nested": true}
		}, want: "must be a scalar"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			apiCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/document" {
					apiCalls++
				}
				_, err := io.WriteString(w, tt.document)
				assert.NoError(t, err)
			}))
			defer server.Close()
			task := openAPITestTask(server.URL + "/document")
			if tt.change != nil {
				tt.change(task)
			}
			_, err := executeOpenAPI(t, task, utils.NewState())
			require.ErrorContains(t, err, tt.want)
			var appErr *temporal.ApplicationError
			require.ErrorAs(t, err, &appErr)
			assert.True(t, appErr.NonRetryable())
			assert.Zero(t, apiCalls)
		})
	}
}

func TestCallOpenAPIRedirectAndHTTPErrors(t *testing.T) {
	for _, tc := range []struct {
		status       int
		redirect     bool
		success      bool
		nonRetryable bool
	}{
		{200, false, true, false},
		{302, false, false, true},
		{302, true, true, false},
		{304, false, false, true},
		{304, true, true, false},
		{400, false, false, true},
		{429, false, false, false},
		{500, false, false, false},
	} {
		t.Run(fmt.Sprintf("%d/redirect=%t", tc.status, tc.redirect), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/document":
					_, err := io.WriteString(w, `{"openapi":"3.0.3","paths":{"/start":{"get":{"operationId":"updatePet"}}}}`)
					assert.NoError(t, err)
				case "/start":
					w.Header().Set("Location", "/end")
					w.WriteHeader(tc.status)
				default:
					w.WriteHeader(http.StatusOK)
				}
			}))
			defer server.Close()
			task := openAPITestTask(server.URL + "/document")
			task.With.Parameters = nil
			task.With.Redirect = tc.redirect
			_, err := executeOpenAPI(t, task, utils.NewState())
			if tc.success {
				require.NoError(t, err)
				return
			}
			var appErr *temporal.ApplicationError
			require.ErrorAs(t, err, &appErr)
			assert.Equal(t, tc.nonRetryable, appErr.NonRetryable())
		})
	}
}

func TestOpenAPIRequestServersAndLimits(t *testing.T) {
	for _, tc := range []struct {
		name     string
		document string
		wantURL  string
		wantErr  string
	}{
		{"relative server", `{"openapi":"3.1.0","servers":[{"url":"../v1"}],
			"paths":{"/pets":{"get":{"operationId":"updatePet"}}}}`, "https://example.com/v1/pets", ""},
		{
			"default server", `{"openapi":"3.0.3","paths":{"/pets":{"get":{"operationId":"updatePet"}}}}`,
			"https://example.com/pets", "",
		},
		{"swagger host and scheme", `{"swagger":"2.0","host":"api.example.com","basePath":"/v2","schemes":["http"],
			"paths":{"/pets":{"get":{"operationId":"updatePet"}}}}`, "http://api.example.com/v2/pets", ""},
		{"unsupported scheme", `{"openapi":"3.0.3","servers":[{"url":"file:///tmp"}],
			"paths":{"/pets":{"get":{"operationId":"updatePet"}}}}`, "", "HTTP or HTTPS"},
		{"server variables", `{"openapi":"3.0.3","servers":[{"url":"https://{host}/v1"}],
			"paths":{"/pets":{"get":{"operationId":"updatePet"}}}}`, "", "server variables are not supported"},
		{"request body reference", `{"openapi":"3.0.3","paths":{"/pets":{"post":{"operationId":"updatePet",
			"requestBody":{"$ref":"#/components/requestBodies/pet"}}}}}`, "", "requestBody references are not supported"},
		{"multipart body", `{"openapi":"3.0.3","paths":{"/pets":{"post":{"operationId":"updatePet",
			"requestBody":{"content":{"multipart/form-data":{}}}}}}}`, "", "only application/json"},
		{
			"path reference", `{"openapi":"3.0.3","paths":{"/pets":{"$ref":"paths.json#/pets"}}}`, "",
			"path references are not supported",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := openAPITestTask("https://example.com/spec/openapi.json")
			task.With.Parameters = nil
			request, err := openAPIRequest([]byte(tc.document), task.With)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantURL, request.Endpoint.String())
		})
	}
}

func TestOpenAPIRequestDoesNotForwardDocumentCredentials(t *testing.T) {
	task := openAPITestTask("https://user:password@example.com/spec.json?token=secret")
	task.With.Parameters = nil
	request, err := openAPIRequest([]byte(`{"swagger":"2.0","paths":{"/pets":{"get":{"operationId":"updatePet"}}}}`), task.With)
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/pets", request.Endpoint.String())
}

func TestCallOpenAPIDocumentHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	_, err := executeOpenAPI(t, openAPITestTask(server.URL), utils.NewState())
	require.ErrorContains(t, err, "404 Not Found")
	var appErr *temporal.ApplicationError
	require.ErrorAs(t, err, &appErr)
	assert.True(t, appErr.NonRetryable())
}

func TestResolveOpenAPIInputs(t *testing.T) {
	task := openAPITestTask("${ $env.DOCUMENT }")
	task.With.Parameters["body"] = map[string]any{"comment": "${ $input.comment }", "attempt": inputAttemptExpr}
	state := resolvedInputsState()
	state.Env["DOCUMENT"] = "https://example.com/openapi.json"
	state.Input = map[string]any{"comment": injectedExpr}
	resolved, inputs, err := ResolveOpenAPIInputs(task, state)
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/openapi.json", resolved.With.Document.Endpoint.String())
	assert.Equal(t, []string{"/parameters/body/attempt"}, inputs.Deferred)
	encoded, err := json.Marshal(resolved.With.Parameters["body"])
	require.NoError(t, err)
	assert.JSONEq(t, `{"comment":"${ $env.API_TOKEN }","attempt":"${ $data.activity.attempt }"}`, string(encoded))
	assert.Equal(t, "${ $env.DOCUMENT }", task.With.Document.Endpoint.String())
	assert.Empty(t, state.ActivityInputs.Deferred)
}
