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

package tasks

import (
	"testing"

	"github.com/open-workflow-specification/sdk-go/v4/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zigflow/zigflow/pkg/utils"
)

func newTestOpenAPITask() *model.CallOpenAPI {
	return &model.CallOpenAPI{
		Call: "openapi",
		With: model.OpenAPIArguments{
			Document:    &model.ExternalResource{Endpoint: model.NewEndpoint("https://example.com/openapi.json")},
			OperationID: "getPet",
		},
	}
}

func TestCallOpenAPITaskBuilder(t *testing.T) {
	task := newTestOpenAPITask()
	b, err := NewTaskBuilder("getPet", task, nil, nil, testEvents, nil, nil)
	require.NoError(t, err)
	require.NoError(t, b.Validate())
	assert.Same(t, task, b.GetTask())
	assert.Equal(t, "getPet", b.GetTaskName())
	fn, err := b.Build()
	require.NoError(t, err)
	assert.NotNil(t, fn)
}

func TestCallOpenAPITaskBuilderValidation(t *testing.T) {
	const documentEndpoint = "document.endpoint"
	tests := []struct {
		name   string
		change func(*model.CallOpenAPI)
		want   string
	}{
		{"missing document", func(task *model.CallOpenAPI) { task.With.Document = nil }, documentEndpoint},
		{"missing endpoint", func(task *model.CallOpenAPI) { task.With.Document.Endpoint = nil }, documentEndpoint},
		{"empty endpoint", func(task *model.CallOpenAPI) { task.With.Document.Endpoint = &model.Endpoint{} }, documentEndpoint},
		{"unsupported scheme", func(task *model.CallOpenAPI) {
			task.With.Document.Endpoint = model.NewEndpoint("file:///tmp/openapi.json")
		}, "HTTP or HTTPS"},
		{"missing operation", func(task *model.CallOpenAPI) { task.With.OperationID = "" }, "operationId"},
		{"invalid output", func(task *model.CallOpenAPI) { task.With.Output = "invalid" }, "output"},
		{"unsupported authentication", func(task *model.CallOpenAPI) {
			task.With.Authentication = &model.ReferenceableAuthenticationPolicy{}
		}, "authentication is not supported"},
		{"unsupported document authentication", func(task *model.CallOpenAPI) {
			task.With.Document.Endpoint = &model.Endpoint{EndpointConfig: &model.EndpointConfiguration{
				URI:            &model.LiteralUri{Value: "https://example.com/openapi.json"},
				Authentication: &model.ReferenceableAuthenticationPolicy{},
			}}
		}, "authentication is not supported"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			task := newTestOpenAPITask()
			tt.change(task)
			b, err := NewTaskBuilder("getPet", task, nil, nil, testEvents, nil, nil)
			require.NoError(t, err)
			require.ErrorContains(t, b.Validate(), tt.want)
		})
	}
}

func TestCallOpenAPITaskBuilderRegistersOncePerWorker(t *testing.T) {
	assertRegistersOncePerWorker(t, "wf-openapi", "fetch",
		func(w *WorkflowRegistryMock, doc *model.Workflow, name string) (TaskBuilder, error) {
			return NewTaskBuilder(name, newTestOpenAPITask(), w, doc, testEvents, nil, nil)
		})
}

func TestCallOpenAPISchedulesResolvedInputs(t *testing.T) {
	task := newTestOpenAPITask()
	task.With.Document.Endpoint = &model.Endpoint{EndpointConfig: &model.EndpointConfiguration{
		RuntimeExpression: model.NewRuntimeExpression(`${ "https://" + $env.HOST + "/openapi.json" }`),
	}}
	task.With.OperationID = `${ "getPet" + ($input.id | tostring) }`
	task.With.Parameters = map[string]any{"comment": commentExpr, "attempt": attemptExpr}
	b, err := NewTaskBuilder(activityInputTask, task, nil, activityInputWorkflow, testEvents, nil, nil)
	require.NoError(t, err)
	require.NoError(t, b.Validate())
	fn, err := b.Build()
	require.NoError(t, err)

	var scheduled *model.CallOpenAPI
	var activityState *utils.State
	err = executeTask(t, fn, func(task *model.CallOpenAPI, _ any, state *utils.State) (any, error) {
		scheduled, activityState = task, state
		return "ok", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/openapi.json", scheduled.With.Document.Endpoint.String())
	assert.Equal(t, "getPet2", scheduled.With.OperationID)
	assert.Equal(t, injectedExpr, scheduled.With.Parameters["comment"])
	assert.Equal(t, attemptExpr, scheduled.With.Parameters["attempt"])
	assert.Equal(t, []string{"/parameters/attempt"}, activityState.ActivityInputs.Deferred)
	assert.Equal(t, commentExpr, task.With.Parameters["comment"])
}
